ARG GO_VERSION=1.27.4
ARG NODE_VERSION=22
FROM golang:${GO_VERSION}-bookworm AS go
FROM node:${NODE_VERSION}-bookworm
COPY --from=go /usr/local/go /usr/local/go
ENV PATH="/usr/local/go/bin:${PATH}" \
    GOTOOLCHAIN=local
