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

# Certificados para chamadas HTTPS e usuário não-root (menor privilégio)
RUN apk --no-cache add ca-certificates && \
    addgroup -S appgroup && \
    adduser -S appuser -G appgroup

# Copia o binário do builder stage com permissão de execução e dono adequado
COPY --from=builder /app/mcp-server /app/mcp-server
RUN chown appuser:appgroup /app/mcp-server && chmod 755 /app/mcp-server

# Executa como usuário não-root
USER appuser

# Porta exposta (informativo)
EXPOSE 7000

# Executa a aplicação
ENTRYPOINT ["./mcp-server"]
