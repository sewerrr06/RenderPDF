FROM golang:1.26-bookworm AS compiler
RUN apt-get update && apt-get install -y --no-install-recommends xz-utils
ARG TARGETARCH
RUN set -eu; case "$TARGETARCH" in \
      arm64) arch=aarch64; sha=491b101aa40a3a7ea82a3f8a6232cabb4e6a7e233810082e5ac812d43fdcd47a ;; \
      amd64) arch=x86_64; sha=a6044cbad2a954deb921167e257e120ac0a16b20339ec01121194ff9d394996d ;; \
      *) exit 1 ;; esac; \
    curl -fsSL --retry 4 "https://github.com/typst/typst/releases/download/v0.14.2/typst-${arch}-unknown-linux-musl.tar.xz" -o /tmp/typst.tar.xz; \
    echo "$sha  /tmp/typst.tar.xz" | sha256sum -c -; \
    mkdir /compiler; tar -xJf /tmp/typst.tar.xz --strip-components=1 -C /compiler

FROM golang:1.26-bookworm AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -tags nomsgpack -trimpath -ldflags="-s -w" -o /out/ ./cmd/api ./cmd/worker ./internal/engine/typstsandbox

FROM debian:bookworm-slim
COPY --from=compiler /compiler/typst /usr/local/bin/typst
COPY --from=compiler /compiler/LICENSE /usr/share/doc/typst/LICENSE
COPY --from=compiler /compiler/NOTICE /usr/share/doc/typst/NOTICE
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY assets/fonts /usr/local/share/fonts
COPY --from=build /out/typstsandbox /usr/local/bin/typst-sandbox
COPY --from=build /out/api /out/worker /app/
USER 65532:65532
CMD ["/app/api"]
