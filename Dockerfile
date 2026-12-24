# renovate: datasource=docker depName=cr.simoncor.net/dockerhub/library/golang
FROM cr.simoncor.net/dockerhub/library/golang:1.27.4-alpine3.23 AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /pacer-server . && mkdir /data

FROM scratch

LABEL org.opencontainers.image.title="Pacer server"
LABEL org.opencontainers.image.vendor="Simon Cornet"
LABEL org.opencontainers.image.source="https://git.simoncor.net/golang/pacer-server"

# for looking up the weather over HTTPS
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /pacer-server /pacer-server
COPY --from=build --chown=1000:1000 /data /data

ENV PACER_DATA=/data
USER 1000:1000
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=6s CMD ["/pacer-server", "health"]
ENTRYPOINT ["/pacer-server"]
