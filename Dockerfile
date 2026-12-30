# Build on the fast build machine and cross-compile for the target (amd64 or arm64).
FROM --platform=$BUILDPLATFORM golang:1.27.5 AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION -X main.commit=$COMMIT" \
    -o /out/log-analyzer ./cmd/analyzer

# Alpine's kubectl 1.37.4-r0 still embeds x/net v0.62.0.
FROM --platform=$BUILDPLATFORM golang:1.27.5 AS kubectl
WORKDIR /kubernetes
ADD --checksum=sha256:c30289c26888ec111ff8320c19333bc2d01d77eb81c8e4daeff5f599bc3c4a4e https://codeload.github.com/kubernetes/kubernetes/tar.gz/f1f5c455cad34a306c94bf844cc68f5feb1ee861 /tmp/kubernetes.tar.gz
RUN tar -xzf /tmp/kubernetes.tar.gz --strip-components=1 && \
    go mod edit -require=golang.org/x/net@v0.64.0 -require=go.opentelemetry.io/otel/trace@v1.47.0
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath \
    -ldflags "-s -w -X k8s.io/component-base/version.gitVersion=v1.37.4+la.1" \
    -o /out/kubectl ./cmd/kubectl
RUN go version -m /out/kubectl | grep -E 'dep[[:space:]]+golang.org/x/net[[:space:]]+v0[.]64[.]0[[:space:]]'

# GitAgent only runs local Git builtins. Keep the package database for the
# shared libraries but leave the shell, package manager and HTTP helpers out.
FROM alpine:3.25 AS runtime
RUN apk add --no-cache git && adduser -D -u 10001 app && \
    mkdir -p /runtime/etc/apk && cp -a /etc/apk/keys /etc/apk/repositories /runtime/etc/apk/ && \
    cp /etc/os-release /runtime/etc/ && \
    apk --no-cache --root /runtime --initdb --no-scripts add musl pcre2 zlib ca-certificates-bundle && \
    mkdir -p /runtime/usr/bin /runtime/usr/share/git-core /runtime/home /runtime/tmp && \
    chmod 1777 /runtime/tmp && cp -a /home/app /runtime/home/ && \
    cp /etc/passwd /etc/group /runtime/etc/ && cp /usr/bin/git /runtime/usr/bin/ && \
    cp -a /usr/share/git-core/templates /runtime/usr/share/git-core/ && \
    apk info -v git > /runtime/usr/share/git-core/version

FROM scratch
COPY --from=runtime /runtime/ /
ENV HOME=/home/app PATH=/usr/local/bin:/usr/bin
COPY --from=kubectl /kubernetes/LICENSES /usr/share/licenses/kubectl
COPY --from=kubectl /out/kubectl /usr/local/bin/kubectl
COPY --from=build /out/log-analyzer /usr/local/bin/log-analyzer
USER 10001
ENTRYPOINT ["log-analyzer"]
