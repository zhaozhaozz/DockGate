# --- web UI -------------------------------------------------------------------
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- server -------------------------------------------------------------------
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./internal/webembed/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/dockgate ./cmd/dockgate \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/dockai ./cmd/dockai

# --- runtime: docker CLI + compose plugin are needed for managed projects -----
FROM docker:29-cli
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /out/dockgate /usr/local/bin/dockgate
COPY --from=build /out/dockai /usr/local/bin/dockai
ENV DOCKGATE_LISTEN=:8080 \
    DOCKGATE_DATA_DIR=/data \
    DOCKGATE_PUBLIC_URL=http://localhost:8080
VOLUME ["/data"]
EXPOSE 8080
ENTRYPOINT ["dockgate"]
