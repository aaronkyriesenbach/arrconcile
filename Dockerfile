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
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/holyarrs-declarative ./cmd/holyarrs-declarative

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/holyarrs-declarative /holyarrs-declarative
USER 1000:1000
ENV HOLYARRS_DECLARATIVE_HEALTH_ADDR=127.0.0.1:8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --retries=3 CMD ["/holyarrs-declarative", "healthcheck", "-addr", "127.0.0.1:8080"]
ENTRYPOINT ["/holyarrs-declarative"]
CMD ["watch"]
LABEL org.opencontainers.image.title="holyarrs-declarative" \
      org.opencontainers.image.description="Declarative configuration reconciler for HolyArrs"
