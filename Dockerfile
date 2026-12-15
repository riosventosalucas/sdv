FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.* ./
RUN go mod download
COPY *.go *.html *.css *.js logo.svg inter.woff2 Inter-LICENSE.txt ./
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /sdv .
FROM alpine:3.23
RUN apk add --no-cache git git-daemon && mkdir /repos && chown 10001 /repos
COPY --from=build /sdv /usr/bin/sdv
USER 10001:10001
ENTRYPOINT ["sdv"]
