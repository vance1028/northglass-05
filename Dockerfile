# syntax=docker/dockerfile:1

# Build stage: compile a static binary, cross-compiling for the target arch.
FROM --platform=$BUILDPLATFORM golang:1.26 AS builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/coldchain .

# Runtime stage: minimal image with only the binary and config.
FROM alpine:3.20 AS runtime
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/coldchain /usr/local/bin/coldchain
COPY config.json /app/config.json
RUN mkdir -p /app/data
EXPOSE 49178
ENTRYPOINT ["/usr/local/bin/coldchain"]
CMD ["-config", "/app/config.json"]
