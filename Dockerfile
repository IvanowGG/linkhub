# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/linkhub ./cmd/linkhub \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="linkhub" \
      org.opencontainers.image.description="Self-hosted link-in-bio page with an admin UI and click stats" \
      org.opencontainers.image.source="https://github.com/IvanowGG/linkhub" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /out/linkhub /usr/local/bin/linkhub
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV LINKHUB_ADDR=:8080 \
    LINKHUB_DB=/data/linkhub.db
EXPOSE 8080
VOLUME ["/data"]
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["linkhub", "healthcheck"]
ENTRYPOINT ["linkhub"]
