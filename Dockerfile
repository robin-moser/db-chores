FROM golang:1.27.4-trixie AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
RUN go build -o /db-chores ./cmd/db-chores

FROM debian:trixie-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends sqlite3 \
    && rm -rf /var/lib/apt/lists/*

RUN install -d -o 65532 -g 65532 /source /backups

COPY --from=build /db-chores /usr/local/bin/db-chores

USER 65532:65532
ENTRYPOINT ["db-chores"]
