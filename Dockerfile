# manivardd: the watcher, the lifecycle, the API and the demo UI in one static binary.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/manivardd ./cmd/manivardd

FROM alpine:3.22
RUN apk add --no-cache ca-certificates && adduser -D -H manivard
COPY --from=build /out/manivardd /usr/local/bin/manivardd
USER manivard
ENV MANIVARD_HTTP_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/manivardd"]
