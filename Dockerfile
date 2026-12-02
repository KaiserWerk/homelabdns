FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /homelabdns ./cmd/server

FROM scratch
COPY --from=build /homelabdns /homelabdns
EXPOSE 8090/udp
ENTRYPOINT ["/homelabdns"]
