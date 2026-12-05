# One image: the Go backend also serves the built frontend.

FROM node:26-alpine AS frontend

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

FROM golang:1.27-alpine AS backend

WORKDIR /app

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/ .

RUN go build -tags "sqlite_fts5" -o app .

# --------------------

FROM alpine:latest

# Install curl for health checks
RUN apk add --no-cache curl

WORKDIR /app

COPY --from=backend /app/app ./main
COPY --from=frontend /app/dist ./public

EXPOSE 8090

ENTRYPOINT ["./main"]
CMD ["serve", "--dir", "/pb_data", "--http", "0.0.0.0:8090"]
