# 离线/受限网络的 Nginx 镜像（无法从 Docker Hub 拉取 nginx:stable-alpine 时）。
#
# 用法：
#   curl -fL -o /tmp/alpine-rootfs.tgz \
#     https://mirrors.aliyun.com/alpine/v3.22/releases/x86_64/alpine-minirootfs-3.22.8-x86_64.tar.gz
#   docker import /tmp/alpine-rootfs.tgz alpine:local
#   docker build -t metaweave-nginx:local deploy/test-env/nginx
#
# 然后：METAWEAVE_NGINX_IMAGE=metaweave-nginx:local bash deploy/test-env/deploy-proxy.sh

FROM alpine:local

RUN sed -i 's|dl-cdn.alpinelinux.org|mirrors.aliyun.com|g' /etc/apk/repositories \
    && apk add --no-cache nginx

EXPOSE 80 443
ENTRYPOINT ["nginx", "-g", "daemon off;"]
