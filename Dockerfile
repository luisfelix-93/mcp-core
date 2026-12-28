# Builder stage
FROM golang:1.25-alpine AS builder

WORKDIR /app

# Instala dependências
COPY go.mod go.sum ./
RUN go mod download

# Copia o código fonte
COPY . .

# Faz o build do binário
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o mcp-server ./cmd/mcp-server/main.go

# Final stage
FROM alpine:latest

WORKDIR /app

# Certificados para chamadas HTTPS
RUN apk --no-cache add ca-certificates

# Copia o binário do builder stage
COPY --from=builder /app/mcp-server .

# Executa a aplicação
ENTRYPOINT ["./mcp-server"]
