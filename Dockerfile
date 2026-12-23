FROM --platform=$BUILDPLATFORM node:22-alpine AS ui
WORKDIR /ui
COPY web/package*.json ./
RUN npm ci --no-fund --no-audit
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/server/ cmd/server/
COPY internal/ internal/
COPY web/embed.go web/
COPY --from=ui /ui/dist/ web/dist/
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags='-s -w' -o /out/server ./cmd/server

FROM alpine:3.22
RUN addgroup -S vq && adduser -S -G vq vq && mkdir /data && chown vq:vq /data
COPY --from=build /out/server /usr/local/bin/voxquill-server
USER vq
ENV VQ_DATA=/data VQ_LISTEN=0.0.0.0:8090
ENTRYPOINT ["/usr/local/bin/voxquill-server"]
