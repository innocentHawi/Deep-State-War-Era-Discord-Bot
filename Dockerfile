FROM golang:1.27.3-bookworm AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY *.go ./
RUN CGO_ENABLED=0 go build -o /out/deep-state .

FROM debian:bookworm-slim
WORKDIR /app

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/deep-state /app/deep-state
COPY welcome.png /app/welcome.png
COPY welcome-media/ /app/welcome-media/
COPY departure.gif /app/departure.gif
RUN chown 65532:65532 /app

USER 65532:65532
ENTRYPOINT ["/app/deep-state"]