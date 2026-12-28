package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/devops247-online/deye-go-exporter/internal/deye"
)

// probe reads the inverter once and prints raw registers next to decoded values.
func probe(ctx context.Context, reader deye.RegisterReader, w io.Writer) error {
	identity := deye.Group{Blocks: []deye.Block{deye.IdentityBlock}}
	regs, err := identity.Read(ctx, reader)
	if err != nil {
		return err
	}
	id, err := deye.ReadIdentity(ctx, reader)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(w, "device type: 0x%04X\nrated power: %.0f W\nfirmware:    %v\n\n", id.DeviceType, id.RatedWatts, id.Firmware)
	printRegisters(w, "identity", regs)

	profile, err := deye.SelectProfile(id)
	if err != nil {
		return err
	}
	for _, part := range []struct {
		name  string
		group *deye.Group
	}{{"measurements", &profile.Fast}, {"settings", &profile.Slow}} {
		regs, err := part.group.Read(ctx, reader)
		if err != nil {
			return err
		}
		printRegisters(w, part.name, regs)
		samples, invalid, err := part.group.Decode(regs)
		if err != nil {
			return err
		}
		for _, s := range samples {
			_, _ = fmt.Fprintln(w, s.Field.Series(), s.Value)
		}
		for _, f := range invalid {
			_, _ = fmt.Fprintln(w, f.Series(), "dropped as implausible")
		}
		_, _ = fmt.Fprintln(w)
	}
	return nil
}

func printRegisters(w io.Writer, name string, regs deye.Registers) {
	_, _ = fmt.Fprintf(w, "%s registers\n", name)
	for _, r := range slices.Sorted(maps.Keys(regs)) {
		if r >= 3 && r <= 7 {
			_, _ = fmt.Fprintf(w, "%5d  hidden (inverter serial number)\n", r)
			continue
		}
		_, _ = fmt.Fprintf(w, "%5d  %6d  0x%04X\n", r, regs[r], regs[r])
	}
	_, _ = fmt.Fprintln(w)
}
