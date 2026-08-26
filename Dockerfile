FROM golang:1.26.1-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOTOOLCHAIN=local go build -trimpath -ldflags="-s -w" -o /out/dataforge ./cmd/server

FROM alpine:3.23
RUN addgroup -S app && adduser -S -G app app && mkdir -p /data && chown app:app /data
COPY --from=build /out/dataforge /usr/local/bin/dataforge
USER app
ENV DATAFORGE_ADDR=:8080 DATAFORGE_DB_PATH=/data/dataforge.db
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/dataforge"]
