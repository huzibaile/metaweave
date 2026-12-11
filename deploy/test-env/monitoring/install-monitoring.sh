#!/usr/bin/env bash
# 部署测试环境监控：Prometheus + Grafana（均只监听 127.0.0.1，经 Nginx 暴露）。
#
# 用法：bash deploy/test-env/monitoring/install-monitoring.sh
# 可选环境变量：
#   PUBLIC_URL        Grafana 对外根地址，默认 https://n100.itea.team:16230/grafana/
#   PROM_PORT         Prometheus 本地端口，默认 19090（避开 clash 占用的 9090）
#   GRAFANA_PORT      Grafana 本地端口，默认 3000
#   AM_PORT           Alertmanager 本地端口，默认 19093
#   ALERT_WEBHOOK_URL 非空时把告警外发到该 webhook；留空仅 Alertmanager UI/API 可见
set -euo pipefail

APP_DIR="${APP_DIR:-$HOME/metaweave/app}"
MON_DIR="${MON_DIR:-$HOME/metaweave/monitoring}"
SECRET_DIR="${SECRET_DIR:-$HOME/metaweave/secrets}"
PUBLIC_URL="${PUBLIC_URL:-https://n100.itea.team:16230/grafana/}"
PROM_PORT="${PROM_PORT:-19090}"
GRAFANA_PORT="${GRAFANA_PORT:-3000}"
PROM_IMAGE="${PROM_IMAGE:-prom/prometheus:v2.55.1}"
GRAFANA_IMAGE="${GRAFANA_IMAGE:-grafana/grafana:11.2.3}"
TEMPO_IMAGE="${TEMPO_IMAGE:-grafana/tempo:2.6.1}"
ALERTMANAGER_IMAGE="${ALERTMANAGER_IMAGE:-prom/alertmanager:v0.28.1}"
AM_PORT="${AM_PORT:-19093}"
ALERT_WEBHOOK_URL="${ALERT_WEBHOOK_URL:-}"

SRC="$APP_DIR/deploy/test-env/monitoring"
mkdir -p "$MON_DIR/prometheus-data" "$MON_DIR/grafana-data" "$MON_DIR/tempo-data" "$MON_DIR/alertmanager-data" "$SECRET_DIR"
# Prometheus 与 Alertmanager 以 nobody(65534)、Grafana 以 uid 472、Tempo 以 uid 10001 运行；数据目录需可写。
chmod 0777 "$MON_DIR/prometheus-data" "$MON_DIR/grafana-data" "$MON_DIR/tempo-data" "$MON_DIR/alertmanager-data"

if [ ! -s "$SECRET_DIR/grafana.admin.password" ]; then
  openssl rand -base64 24 | tr -d '/+=' > "$SECRET_DIR/grafana.admin.password"
  chmod 600 "$SECRET_DIR/grafana.admin.password"
  echo "已生成 Grafana 管理员密码：$SECRET_DIR/grafana.admin.password"
fi

docker rm -f metaweave-prometheus metaweave-grafana metaweave-tempo metaweave-alertmanager >/dev/null 2>&1 || true

# Alertmanager 配置：默认 null receiver（仅 UI/API 可见），配置了 webhook 才外发。
if [[ -n "$ALERT_WEBHOOK_URL" ]]; then
  WEBHOOK_BLOCK="    webhook_configs:
      - url: '$ALERT_WEBHOOK_URL'
        send_resolved: true"
else
  WEBHOOK_BLOCK="    # 未配置 ALERT_WEBHOOK_URL：仅 UI/API 可见，不外发。"
fi
cat > "$MON_DIR/alertmanager.yml" <<YML
global:
  resolve_timeout: 5m

route:
  receiver: default
  group_by: [alertname, severity]
  group_wait: 10s
  group_interval: 1m
  repeat_interval: 4h

inhibit_rules:
  - source_match:
      severity: critical
    target_match:
      severity: warning
    equal: [alertname]

receivers:
  - name: default
$WEBHOOK_BLOCK
YML

docker run -d --name metaweave-alertmanager \
  --network host --restart unless-stopped \
  --label metaweave.role=monitoring \
  -v "$MON_DIR/alertmanager.yml:/etc/alertmanager/alertmanager.yml:ro" \
  -v "$MON_DIR/alertmanager-data:/alertmanager" \
  "$ALERTMANAGER_IMAGE" \
  --config.file=/etc/alertmanager/alertmanager.yml \
  --storage.path=/alertmanager \
  --web.listen-address="127.0.0.1:$AM_PORT" >/dev/null

docker run -d --name metaweave-prometheus \
  --network host --restart unless-stopped \
  --label metaweave.role=monitoring \
  -v "$SRC/prometheus.yml:/etc/prometheus/prometheus.yml:ro" \
  -v "$APP_DIR/deploy/test-env/alert-rules.yml:/etc/prometheus/alert-rules.yml:ro" \
  -v "$MON_DIR/prometheus-data:/prometheus" \
  "$PROM_IMAGE" \
  --config.file=/etc/prometheus/prometheus.yml \
  --storage.tsdb.path=/prometheus \
  --storage.tsdb.retention.time=15d \
  --web.listen-address="127.0.0.1:$PROM_PORT" >/dev/null

docker run -d --name metaweave-grafana \
  --network host --restart unless-stopped \
  --label metaweave.role=monitoring \
  -v "$MON_DIR/grafana-data:/var/lib/grafana" \
  -v "$SRC/grafana/provisioning:/etc/grafana/provisioning:ro" \
  -v "$SRC/grafana/dashboards:/etc/grafana/dashboards:ro" \
  -e GF_SERVER_HTTP_ADDR=127.0.0.1 \
  -e GF_SERVER_HTTP_PORT="$GRAFANA_PORT" \
  -e GF_SERVER_ROOT_URL="$PUBLIC_URL" \
  -e GF_SERVER_SERVE_FROM_SUB_PATH=true \
  -e GF_SECURITY_ADMIN_PASSWORD="$(cat "$SECRET_DIR/grafana.admin.password")" \
  -e GF_USERS_ALLOW_SIGN_UP=false \
  -e GF_ANALYTICS_REPORTING_ENABLED=false \
  -e GF_ANALYTICS_CHECK_FOR_UPDATES=false \
  "$GRAFANA_IMAGE" >/dev/null

docker run -d --name metaweave-tempo \
  --network host --restart unless-stopped \
  --label metaweave.role=monitoring \
  -v "$SRC/tempo.yml:/etc/tempo.yml:ro" \
  -v "$MON_DIR/tempo-data:/var/tempo" \
  "$TEMPO_IMAGE" -config.file=/etc/tempo.yml >/dev/null

for i in $(seq 1 30); do
  if curl -fsS -m 2 "http://127.0.0.1:$PROM_PORT/-/ready" >/dev/null 2>&1 \
    && curl -fsS -m 2 "http://127.0.0.1:$GRAFANA_PORT/api/health" >/dev/null 2>&1 \
    && curl -fsS -m 2 "http://127.0.0.1:3200/ready" >/dev/null 2>&1 \
    && curl -fsS -m 2 "http://127.0.0.1:$AM_PORT/-/ready" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

curl -fsS -m 3 "http://127.0.0.1:$PROM_PORT/-/ready" >/dev/null
curl -fsS -m 3 "http://127.0.0.1:$GRAFANA_PORT/api/health" >/dev/null
curl -fsS -m 3 "http://127.0.0.1:3200/ready" >/dev/null
curl -fsS -m 3 "http://127.0.0.1:$AM_PORT/-/ready" >/dev/null
echo "monitoring ready: prometheus=127.0.0.1:$PROM_PORT grafana=127.0.0.1:$GRAFANA_PORT tempo=127.0.0.1:3200 alertmanager=127.0.0.1:$AM_PORT"
