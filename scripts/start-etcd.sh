#!/bin/sh
# 本地开发专用；通过 Compose 管理自己的 etcd 容器，不清理数据目录。
set -eu
name=game-push-etcd
data_dir=${HOME}/podman/etcd
compose_file=$data_dir/docker-compose.yml
mkdir -p "$data_dir"
[ -f "$compose_file" ] || { echo "缺少 Compose 配置：$compose_file" >&2; exit 1; }
podman compose -f "$compose_file" up -d >/dev/null
attempt=0
until podman exec "$name" /usr/local/bin/etcdctl endpoint health; do
  attempt=$((attempt+1)); [ "$attempt" -lt 15 ] || exit 1
  sleep 1
done
