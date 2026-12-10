#!/usr/bin/env bash
# 数据库逻辑备份：pg_dump 自定义格式 + 校验和 + 保留策略。
# 在部署服务器上执行；需要 docker 访问 metaweave-postgres。
set -euo pipefail

CONTAINER=${CONTAINER:-metaweave-postgres}
DATABASE=${DATABASE:-metaweave}
ROOT=${METAWEAVE_ROOT:-$HOME/metaweave}
DEST="$ROOT/backups"
KEEP=${KEEP:-7}

if ! docker inspect "$CONTAINER" >/dev/null 2>&1; then
  echo "备份失败：容器 $CONTAINER 不存在" >&2
  exit 1
fi

mkdir -p "$DEST"
stamp=$(date -u +%Y%m%dT%H%M%SZ)
file="$DEST/$DATABASE-$stamp.dump"

# 自定义格式支持 pg_restore 选择性恢复，并且自带压缩。
docker exec "$CONTAINER" pg_dump -U postgres -d "$DATABASE" -Fc -f /tmp/metaweave-backup.dump
docker cp "$CONTAINER":/tmp/metaweave-backup.dump "$file"
docker exec "$CONTAINER" rm -f /tmp/metaweave-backup.dump

# 生存性检查：pg_restore --list 必须能解析出对象清单。
objects=$(docker exec -i "$CONTAINER" pg_restore --list < "$file" | grep -vc '^;' || true)
if [ "${objects:-0}" -lt 10 ]; then
  echo "备份失败：对象数异常（$objects）" >&2
  rm -f "$file"
  exit 1
fi

sha256sum "$file" > "$file.sha256"
size=$(stat -c%s "$file")

# 只保留最近 KEEP 份（默认 7）。
find "$DEST" -maxdepth 1 -name "$DATABASE-*.dump" -printf '%T@ %p\n' \
  | sort -rn | tail -n +$((KEEP + 1)) | cut -d' ' -f2- | while read -r old; do
    rm -f "$old" "$old.sha256"
  done

echo "备份完成：$file"
echo "大小：$size bytes，对象数：$objects"
echo "校验和：$(cat "$file.sha256")"
