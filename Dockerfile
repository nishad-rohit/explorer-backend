# --------------------------
# Stage 1: Build Go binary (only if needed)
# --------------------------
FROM golang:1.25.1-alpine AS builder

WORKDIR /explorer-backend

# Copy Go modules first for caching
COPY go.mod go.sum ./
RUN go mod download

# Copy the rest of the source
COPY . .

RUN if [ ! -f ./explorer_app ]; then \
        go build -o explorer_app ./cmd/server/*.go; \
    fi


FROM alpine:3.20

# Create non-root user and app directory
RUN adduser -D -u 1001 appuser \
    && mkdir -p /app/logs \
    && chown -R appuser:appuser /app

WORKDIR /app

# Copy binary (built or pre-existing) and cfg.env
COPY --from=builder /explorer-backend/explorer_app .
# COPY cfg.env .

USER appuser

EXPOSE 3333

ENTRYPOINT ["./explorer_app"]
