# syntax=docker/dockerfile:1

# The NotGarupa server image: devserver and levelconv, plus deploy/seed.sh,
# which installs the engine and generates the resource packs from the GitHub
# Releases into /data before the server starts (deploy/entrypoint.sh).

ARG GO_VERSION=1.26.10
ARG ALPINE_VERSION=3.24

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine${ALPINE_VERSION} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev
ENV CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH
RUN go build -trimpath -ldflags "-s -w -X main.buildVersion=$VERSION" -o /out/devserver ./cmd/devserver \
	&& go build -trimpath -ldflags "-s -w" -o /out/levelconv ./cmd/levelconv

FROM alpine:${ALPINE_VERSION}
RUN apk add --no-cache ca-certificates curl jq su-exec tzdata \
	&& adduser -D -H -u 10001 notgarupa
COPY --from=build /out/ /app/
COPY deploy/entrypoint.sh deploy/seed.sh /app/
ENV NOTGARUPA_ADDR=:8080 \
	NOTGARUPA_DIST=/data/engine \
	NOTGARUPA_RESOURCES=/data/engine/resources.json \
	NOTGARUPA_PACK=/data/packs/skin,/data/packs/effect,/data/packs/particle,/data/packs/background \
	NOTGARUPA_OFFICIAL_CACHE=/data/cache/official
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30m \
	CMD wget -qO /dev/null http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/app/entrypoint.sh"]
