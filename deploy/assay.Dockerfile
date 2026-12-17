# Assay, the asset-safety scanner Umbra asks about every asset. Built from Assay's own tagged release;
# Manivard copies none of its code (see README, "How I use Assay and Plumbline").
FROM golang:1.26-alpine AS build
RUN CGO_ENABLED=0 GOBIN=/out go install github.com/use-assay/assay/cmd/assay@v0.1.0

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/assay /usr/local/bin/assay
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/assay", "serve", "-addr", "0.0.0.0:8090", "-horizon", "https://horizon-testnet.stellar.org", "-network", "testnet"]
