GOOS   ?= linux
GOARCH ?= amd64

GO_LDFLAGS := -ldflags "-s -w"
PKG        := ./cmd/balancescope/
DST        := ./bin
BINARY     := balancescope
WEB_DIR    := ./web
WEB_OUT    := ./internal/web/static

.PHONY: build frontend dev clean

# 前端构建产物直接写入 internal/web/static，由 go:embed 打包进二进制。
frontend:
	@cd $(WEB_DIR) && bun install --frozen-lockfile && bun run build

build: frontend
	@mkdir -p $(DST)
	@GOOS=$(GOOS) GOARCH=$(GOARCH) go build $(GO_LDFLAGS) -o $(DST)/$(BINARY) $(PKG)

# 本地开发：Vite 开发服务器代理 /api 与 /auth 到 127.0.0.1:8080，需先运行 go run ./cmd/balancescope run。
dev:
	@cd $(WEB_DIR) && bun run dev

clean:
	@go clean
	@rm -rf $(DST) $(WEB_OUT)/
