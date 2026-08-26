# BENZHI_README

这是一个 Go 后端服务，用于甘肃数据要素流通场景中的可信数据产品发布、审批、授权、异步交付、回执对账与归档治理。

## 标准构建、运行和测试命令

进入容器后执行：

```bash
# 编译
cd '/app' && GOTOOLCHAIN=local go build ./...

# 启动
cd '/app' && GOTOOLCHAIN=local go run ./cmd/server

# 测试
cd '/app' && GOTOOLCHAIN=local go test ./...
```

## Docker 构建和进入容器

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh dataforge-g14-v2-amd64 linux/amd64
./build_benzhi_docker.sh dataforge-g14-v2-arm64 linux/arm64
docker run -it dataforge-g14-v2-amd64:latest
docker run -it --platform linux/arm64 dataforge-g14-v2-arm64:latest
```
