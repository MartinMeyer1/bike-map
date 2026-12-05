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

# Static binary: the runtime image has no libc.
RUN CGO_ENABLED=0 go build -tags "sqlite_fts5" -o app .

# What scratch lacks and the backend needs: CA certificates (HTTPS to Google
# for the OAuth login) and a writable /tmp (PocketBase spills request bodies
# over 16 MB there, and uses it for backups).
RUN mkdir -p /rootfs/tmp /rootfs/etc/ssl/certs \
 && chmod 1777 /rootfs/tmp \
 && cp /etc/ssl/certs/ca-certificates.crt /rootfs/etc/ssl/certs/

# --------------------

# Nothing but the binary, the frontend, CA certificates and /tmp: no shell,
# no packages. To get a shell next to a running container:
#   docker run --rm -it --pid=container:<name> --network=container:<name> --volumes-from <name> busybox sh
FROM scratch

COPY --from=backend /rootfs/ /

WORKDIR /app

COPY --from=backend /app/app ./main
COPY --from=frontend /app/dist ./public

EXPOSE 8090

ENTRYPOINT ["./main"]
CMD ["serve", "--dir", "/pb_data", "--http", "0.0.0.0:8090"]
