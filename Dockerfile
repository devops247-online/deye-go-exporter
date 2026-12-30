FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETOS TARGETARCH TARGETVARIANT VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
# -s -w drops debug data, -l (no inlining) makes the program about 10% smaller.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -gcflags=all=-l -ldflags "-s -w -X main.version=$VERSION" -o /out/deye-go-exporter .

# Nothing but the binary: it opens plain TCP connections and needs no other files.
FROM scratch
COPY --from=build /out/deye-go-exporter /deye-go-exporter
USER 65532:65532
EXPOSE 9105
ENTRYPOINT ["/deye-go-exporter"]
