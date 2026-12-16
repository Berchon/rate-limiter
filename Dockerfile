# Stage 1: Build static Go binary (mirroring Docker Official Images to avoid Docker Hub rate limits)
FROM --platform=$BUILDPLATFORM public.ecr.aws/docker/library/golang:1.26.4-alpine AS builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG APP_VERSION=dev

WORKDIR /src

# Cache Go modules before copying application source
COPY go.mod go.sum ./
RUN go mod download

# Copy application source and compile a static binary
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X github.com/Berchon/rate-limiter/internal/infra/config.BuildVersion=${APP_VERSION}" -o /out/rate-limiter ./cmd/webapp

# Stage 2: Minimal non-root runtime image
FROM public.ecr.aws/docker/library/alpine:3.21

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S appgroup \
    && adduser -S -G appgroup appuser

WORKDIR /app

COPY --from=builder --chown=appuser:appgroup /out/rate-limiter /app/rate-limiter

USER appuser

ENV PORT=8080
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q -O /dev/null -T 2 "http://127.0.0.1:${PORT}/health" || exit 1

ENTRYPOINT ["/app/rate-limiter"]
