# Container image of the OPC UA adapter (Go). The Python preview adapters
# have their own image (adapters/Dockerfile) and are not part of releases.
# Built for linux/amd64 and linux/arm64 with docker buildx
# (docs/RELEASING.md); the build stage cross-compiles on the build platform.
# The Go version is the go line of go.mod (scripts/check_toolchain.sh).
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine3.24 AS build
ARG VERSION=dev
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/trailsource ./cmd/trailsource
# Licence, notice and the full third-party licence texts (NOTICE lists the
# components; scripts/third_party_licenses.sh writes third_party/licenses).
# Their permissions are set here and not taken from the checkout: built from
# one that only its owner could read, the image of 0.1.5 held texts that the
# user of the image could not read.
RUN mkdir -p /out/licenses/third_party \
    && cp LICENSE NOTICE /out/licenses/ \
    && cp -R third_party/licenses /out/licenses/third_party/licenses \
    && chmod -R u=rwX,go=rX /out/licenses

FROM alpine:3.24
RUN adduser -D -H -u 10001 appuser && mkdir -p /state /journal /pki && chown appuser /state /journal /pki
COPY --from=build /out/trailsource /usr/local/bin/trailsource
COPY --from=build /out/licenses /usr/share/licenses/trailsource
USER 10001
ENTRYPOINT ["trailsource"]
CMD ["help"]
