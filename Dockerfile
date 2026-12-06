# Argos Builder: one small container, no build step for the page.
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/argos-builder ./cmd/argos-builder

FROM alpine:3.21
RUN adduser -D -u 1000 builder && mkdir -p /data && chown builder /data
COPY --from=build /out/argos-builder /usr/local/bin/argos-builder
USER builder
ENV AB_ADDR=:8082 AB_MODELS_DIR=/models AB_DATA=/data
EXPOSE 8082
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8082/healthz || exit 1
ENTRYPOINT ["argos-builder"]
