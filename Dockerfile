FROM node:24-bookworm-slim AS frontend
WORKDIR /build/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.26-bookworm AS backend
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY internal/ ./internal/
RUN CGO_ENABLED=0 go build -tags=nomsgpack -trimpath -ldflags="-s -w" -o /out/quoteflow .

FROM alpine:3.23
WORKDIR /app
RUN addgroup -g 10001 -S quoteflow \
    && adduser -u 10001 -S -G quoteflow quoteflow \
    && mkdir -p /app/data && chown quoteflow:quoteflow /app/data
COPY --from=backend /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=backend /out/quoteflow ./quoteflow
COPY --from=frontend /build/web/dist ./web/dist
ENV QUOTEFLOW_CONTAINER=1
USER 10001:10001
EXPOSE 8787
ENTRYPOINT ["/app/quoteflow"]
