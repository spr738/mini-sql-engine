FROM golang:1.26-alpine AS build
WORKDIR /src
COPY . .
RUN go build -o /minisql .
FROM alpine:3.22
COPY --from=build /minisql /usr/local/bin/minisql
WORKDIR /data
ENTRYPOINT ["minisql"]
