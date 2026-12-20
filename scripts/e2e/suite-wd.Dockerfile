ARG GO_VERSION=1.27
ARG DOCKER_CLI_IMAGE=docker:27-cli
FROM ${DOCKER_CLI_IMAGE} AS docker

FROM golang:${GO_VERSION}-bookworm
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
