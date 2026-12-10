FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/arrconcile ./cmd/arrconcile

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/arrconcile /arrconcile
USER 1000:1000
ENV ARRCONCILE_HEALTH_ADDR=127.0.0.1:8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --retries=3 CMD ["/arrconcile", "healthcheck", "-addr", "127.0.0.1:8080"]
ENTRYPOINT ["/arrconcile"]
CMD ["watch"]
LABEL org.opencontainers.image.title="arrconcile" \
      org.opencontainers.image.description="Declarative configuration reconciler for HolyArrs"
