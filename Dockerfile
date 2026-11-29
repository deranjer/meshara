FROM node:22-alpine AS frontend
WORKDIR /src/web
RUN corepack enable && corepack prepare pnpm@11.5.2 --activate
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.25-alpine AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed.go ./web/
COPY --from=frontend /src/web/dist/ ./web/dist/
RUN CGO_ENABLED=0 go build -trimpath -o /out/meshara ./cmd/meshara

FROM alpine:3.22
RUN apk add --no-cache ca-certificates \
    && addgroup -S meshara \
    && adduser -S -D -H -G meshara meshara
COPY --from=backend /out/meshara /usr/local/bin/meshara
ENV MESHARA_ADDR=0.0.0.0:8080
USER meshara
EXPOSE 8080
HEALTHCHECK CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/meshara"]
