FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 go build -o /cache-cdn .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=build /cache-cdn /usr/local/bin/cache-cdn
ENTRYPOINT ["cache-cdn"]
