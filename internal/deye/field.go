// Package deye knows what the registers of a Deye inverter mean.
package deye

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// RegisterReader is a transport: it reads count holding registers from start.
type RegisterReader interface {
	ReadHolding(ctx context.Context, start, count uint16) ([]uint16, error)
	Close() error
}

// Registers holds raw values by address.
type Registers map[uint16]uint16

// Block is a range of registers read in one request.
type Block struct{ Start, Count uint16 }

// Label is one metric label.
type Label struct{ Name, Value string }

// Bits selects bits of a register. The zero value selects none.
type Bits struct{ Register, Mask uint16 }

// Field describes one series and how to decode it.
type Field struct {
	Name, Help string
	Counter    bool
	Labels     []Label

	Regs       []uint16 // one register, or two with the low word first
	Signed     bool     // for a single register
	Mask       uint16   // applied to a single register when not 0
	HHMM       bool     // a time of day, published as seconds after midnight
	ZeroAbsent bool     // 0 means the device does not report this value
	AbsentWhen Bits     // the device says that this value means nothing now
	// Names turns a setting into an info series: always 1, with the setting in a "value"
	// label. A setting without a name is given as its number.
	Names  map[int64]string
	Offset float64
	Scale  float64
	// ScaleUnit10 replaces Scale when unitRegister reads 10; 0 leaves Scale in place.
	ScaleUnit10 float64
	Min, Max    float64 // plausible range, inclusive
}

// Series returns the field in Prometheus notation, for logs and lookups.
func (f *Field) Series() string {
	if len(f.Labels) == 0 {
		return f.Name
	}
	parts := make([]string, len(f.Labels))
	for i, l := range f.Labels {
		parts[i] = fmt.Sprintf("%s=%q", l.Name, l.Value)
	}
	return f.Name + "{" + strings.Join(parts, ",") + "}"
}

// Sample is one decoded value.
type Sample struct {
	Field *Field
	Value float64
}

// Group is a set of fields read and decoded together.
type Group struct {
	Blocks []Block
	Fields []Field
	Scaled bool // some fields depend on unitRegister, which the first block contains
}

// Read reads every block of the group, or fails. The blocks take several requests, so
// a scaled group fails when the power unit changed between them.
func (g *Group) Read(ctx context.Context, r RegisterReader) (Registers, error) {
	regs := make(Registers)
	for _, b := range g.Blocks {
		if err := readBlock(ctx, r, b, regs); err != nil {
			return nil, err
		}
	}
	if g.Scaled {
		after := make(Registers)
		if err := readBlock(ctx, r, Block{Start: unitRegister, Count: 1}, after); err != nil {
			return nil, err
		}
		if before, now := regs[unitRegister], after[unitRegister]; before != now {
			return nil, fmt.Errorf("the power unit in register %d changed from %d to %d during the read", unitRegister, before, now)
		}
	}
	return regs, nil
}

func readBlock(ctx context.Context, r RegisterReader, b Block, into Registers) error {
	values, err := r.ReadHolding(ctx, b.Start, b.Count)
	if err != nil {
		return err
	}
	for i, v := range values {
		into[b.Start+uint16(i)] = v //nolint:gosec // at most 125 registers
	}
	return nil
}

// Decode turns registers into samples. Fields outside their plausible range are
// returned in invalid; a missing register or an unknown power unit fails the group.
func (g *Group) Decode(regs Registers) (samples []Sample, invalid []*Field, err error) {
	unit := regs[unitRegister]
	if unit != 0 && unit != 1 && unit != 10 {
		return nil, nil, fmt.Errorf("register %d reports a power unit of %d W, known are 1 and 10", unitRegister, unit)
	}
	samples = make([]Sample, 0, len(g.Fields))
	for i := range g.Fields {
		f := &g.Fields[i]
		raw, err := f.raw(regs)
		if err != nil {
			return nil, nil, err
		}
		if (raw == 0 && f.ZeroAbsent) || regs[f.AbsentWhen.Register]&f.AbsentWhen.Mask != 0 {
			continue
		}
		value := f.convert(raw, unit == 10)
		if !(value >= f.Min && value <= f.Max) { // also true for NaN
			invalid = append(invalid, f)
			continue
		}
		if f.Names != nil {
			f, value = f.named(raw), 1
		}
		samples = append(samples, Sample{Field: f, Value: value})
	}
	return samples, invalid, nil
}

// named returns the info series for one value of a setting.
func (f *Field) named(raw int64) *Field {
	name, ok := f.Names[raw]
	if !ok {
		name = strconv.FormatInt(raw, 10)
	}
	info := *f
	info.Labels = append(slices.Clone(f.Labels), Label{Name: "value", Value: name})
	return &info
}

func (f *Field) raw(regs Registers) (int64, error) {
	var raw int64
	for i, r := range f.Regs {
		v, ok := regs[r]
		if !ok {
			return 0, fmt.Errorf("%s: register %d was not read", f.Name, r)
		}
		raw |= int64(v) << (16 * i)
	}
	if f.Mask != 0 {
		raw &= int64(f.Mask)
	}
	if f.Signed {
		raw = int64(int16(raw)) //nolint:gosec // reinterprets the 16 bits as signed
	}
	return raw, nil
}

func (f *Field) convert(raw int64, unit10 bool) float64 {
	if f.HHMM {
		hours, minutes := raw/100, raw%100
		if hours > 23 || minutes > 59 {
			return math.NaN()
		}
		return float64(hours*3600 + minutes*60)
	}
	scale := f.Scale
	if unit10 && f.ScaleUnit10 != 0 {
		scale = f.ScaleUnit10
	}
	// No register is finer than 0.01; rounding hides binary fractions such as 53.190000000000005.
	return math.Round((float64(raw)-f.Offset)*scale*1000) / 1000
}
