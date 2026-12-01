FROM golang:1.23-bookworm AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/provisioner ./cmd/provisioner

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/provisioner /app/provisioner
USER nonroot:nonroot
ENTRYPOINT ["/app/provisioner"]
