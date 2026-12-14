# MetaWeave 服务镜像（从源码构建）。
#
# 用法（服务器上）：git pull 后执行
#   docker build -t metaweave:test .
# 构建阶段包含 Go 工具链，运行阶段是 scratch 空镜像，只拷贝静态二进制。
# 需要预编译二进制（无 Go 工具链的离线环境）时改用 deploy/test-env/Dockerfile。

ARG GO_IMAGE=golang:1.27.5-bookworm

FROM ${GO_IMAGE} AS build

ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath -ldflags='-s -w' \
    -o /out/metaweave ./cmd/metaweave

FROM scratch

COPY --from=build /out/metaweave /metaweave

EXPOSE 8080
ENTRYPOINT ["/metaweave"]
CMD ["serve"]
