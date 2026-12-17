# Kettle & Kiln, the demo marketplace, for the hosted demo. Build the binary first:
#   CGO_ENABLED=0 GOOS=linux go build -trimpath -o examples/marketplace/kettle-and-kiln ./examples/marketplace
FROM gcr.io/distroless/static-debian12:nonroot
COPY kettle-and-kiln /usr/local/bin/kettle-and-kiln
ENV SHOP_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/kettle-and-kiln"]
