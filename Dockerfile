# Build a static binary on the build machine's own platform (cross-compiling
# for the target, so multi-arch builds need no emulation), then ship it on a
# minimal distroless base.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
ARG TARGETOS TARGETARCH
ARG VERSION=docker
ARG COMMIT=none
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -ldflags "-s -w -X github.com/Leo-Zh9/vantage/internal/version.Version=${VERSION} -X github.com/Leo-Zh9/vantage/internal/version.Commit=${COMMIT}" \
    -o /vantage ./cmd/vantage

FROM gcr.io/distroless/static-debian12
COPY --from=build /vantage /vantage
EXPOSE 8080 9090
ENTRYPOINT ["/vantage"]
