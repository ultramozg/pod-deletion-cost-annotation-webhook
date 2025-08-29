FROM golang:1.22 AS builder

WORKDIR /app
COPY main.go .
COPY go.mod go.mod
COPY go.sum go.sum
RUN go mod download
RUN CGO_ENABLED=0 GOOS=linux go build -o webhook main.go

FROM alpine:latest
WORKDIR /
COPY --from=builder /app/webhook webhook
EXPOSE 443

ENTRYPOINT ["/webhook"]
