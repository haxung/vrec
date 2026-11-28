ARG DEBIAN_MIRROR=deb.debian.org

FROM golang:1.26-trixie AS build
ARG DEBIAN_MIRROR

RUN sed -i "s|http://deb.debian.org|https://${DEBIAN_MIRROR}|g" /etc/apt/sources.list.d/debian.sources \
    && apt-get update \
    && apt-get install -y --no-install-recommends \
        gcc libc6-dev pkg-config libavformat-dev libavcodec-dev libavutil-dev \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src
ENV CGO_ENABLED=1 GOTOOLCHAIN=local

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go build -trimpath -o /out/vrec ./cmd \
    && go build -trimpath -o /out/vrec-local ./cmd/local \
    && go build -trimpath -o /out/vrec-accounts ./cmd/accounts

FROM debian:13-slim
ARG DEBIAN_MIRROR

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN sed -i "s|http://deb.debian.org|https://${DEBIAN_MIRROR}|g" /etc/apt/sources.list.d/debian.sources \
    && apt-get -o Acquire::https::CAInfo=/etc/ssl/certs/ca-certificates.crt update \
    && apt-get -o Acquire::https::CAInfo=/etc/ssl/certs/ca-certificates.crt install -y --no-install-recommends \
        ca-certificates libavformat61 libavcodec61 libavutil59 \
    && rm -rf /var/lib/apt/lists/* \
    && install -d -m 0750 -o 10001 -g 10001 /data

COPY --from=build /out/vrec /out/vrec-local /out/vrec-accounts /usr/local/bin/

WORKDIR /data
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/vrec"]
CMD ["-path", "/config/config.toml"]
