# One image: the Go backend also serves the built frontend.

FROM node:26.14.0-alpine3.25@sha256:454d0b047f8c94058fee4e5c4c05c6ff84eb61989321c334cbb6f343f295a9eb AS frontend

WORKDIR /app

COPY frontend/package*.json ./
RUN npm ci --fetch-timeout=300000 --fetch-retry-mintimeout=20000 --fetch-retry-maxtimeout=120000

COPY frontend/ .

ARG VITE_API_BASE_URL
ARG VITE_BROUTER_BASE_URL
ENV VITE_API_BASE_URL=$VITE_API_BASE_URL
ENV VITE_BROUTER_BASE_URL=$VITE_BROUTER_BASE_URL

RUN npm run build

# --------------------

FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS backend

WORKDIR /app

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/ .

RUN go build -tags "sqlite_fts5" -o app .

# --------------------

FROM alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc

# Install curl for health checks
RUN apk add --no-cache curl

WORKDIR /app

COPY --from=backend /app/app ./main
COPY --from=frontend /app/dist ./public

EXPOSE 8090

ENTRYPOINT ["./main"]
CMD ["serve", "--dir", "/pb_data", "--http", "0.0.0.0:8090"]
