# Kettle & Kiln, the demo marketplace. It uses only sdk/go from this repository, so build from the repo root.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/kettle-and-kiln ./examples/marketplace

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/kettle-and-kiln /usr/local/bin/kettle-and-kiln
ENV SHOP_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/kettle-and-kiln"]
