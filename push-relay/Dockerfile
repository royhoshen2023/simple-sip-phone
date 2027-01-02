# SipPhone push relay: a static Go binary on an empty image (no shell, no package manager).
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY *.go ./
COPY panel ./panel
# The database folder, owned by the relay's user: a new Docker volume mounted on /data starts as a copy.
RUN CGO_ENABLED=0 go test ./... \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /relay . \
 && mkdir -m 700 /data

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /relay /relay
COPY --from=build --chown=65534:65534 /data /data
USER 65534:65534
EXPOSE 8080
VOLUME /data
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/relay", "-healthcheck"]
ENTRYPOINT ["/relay"]
