# syntax=docker/dockerfile:1

# The NotGarupa server image: launcher, devserver and levelconv, plus
# deploy/seed.sh, which installs the engine and generates the resource packs
# from the GitHub Releases into /data (before the server starts,
# deploy/entrypoint.sh, and on demand). The launcher runs devserver, follows
# the releases and switches versions without downtime; devserver follows
# /data/active.json without a restart.

ARG GO_VERSION=1.27.5
ARG ALPINE_VERSION=3.24

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine${ALPINE_VERSION} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN ./scripts/build-web.sh
ARG TARGETOS TARGETARCH VERSION=dev
ENV CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH
RUN go build -trimpath -ldflags "-s -w -X main.buildVersion=$VERSION" -o /out/devserver ./cmd/devserver \
	&& go build -trimpath -ldflags "-s -w" -o /out/levelconv ./cmd/levelconv \
	&& go build -trimpath -ldflags "-s -w" -o /out/launcher ./cmd/launcher \
	&& go build -trimpath -ldflags "-s -w" -o /out/ngadmin ./cmd/ngadmin

FROM alpine:${ALPINE_VERSION}
RUN apk add --no-cache ca-certificates curl jq su-exec tzdata \
	&& adduser -D -H -u 10001 notgarupa
COPY --from=build /out/ /app/
COPY deploy/entrypoint.sh deploy/seed.sh /app/
ENV NOTGARUPA_ADDR=:8080 \
	NOTGARUPA_ACTIVE=/data/active.json \
	NOTGARUPA_OFFICIAL_CACHE=/data/cache/official \
	NOTGARUPA_UPLOADS=/data/uploads
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30m \
	CMD wget -qO /dev/null http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/app/entrypoint.sh"]
