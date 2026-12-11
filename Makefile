.PHONY: dev-up dev-down dev-logs dev-init-bucket dev-service dev-worker dev-cron test-coverage

COVERAGE_FILE ?= /tmp/go-layout-coverage.out
COVERAGE_MIN ?= 60.0

dev-up:
	docker-compose -f docker-compose.dev.yml up -d
	@echo "等待服务启动..."
	@sleep 5
	@echo "MySQL: localhost:3306"
	@echo "Redis: localhost:6379"
	@echo "MinIO API: localhost:9000"
	@echo "MinIO Console: localhost:9001 (minioadmin / minioadmin123)"

dev-down:
	docker-compose -f docker-compose.dev.yml down

dev-logs:
	docker-compose -f docker-compose.dev.yml logs -f

dev-init-bucket:
	@echo "创建 MinIO bucket..."
	docker exec go-layout-minio mc alias set local http://localhost:9000 minioadmin minioadmin123
	docker exec go-layout-minio mc mb local/gin-layout --ignore-existing
	docker exec go-layout-minio mc anonymous set download local/gin-layout/public
	@echo "Bucket 创建完成"

# 先创建共享目录，避免多个 Air 进程同时尝试首次创建。
dev-service dev-worker dev-cron: | tmp

tmp:
	mkdir -p $@

dev-service:
	air -c .air.toml

dev-worker:
	air -c .air.worker.toml

dev-cron:
	air -c .air.cron.toml

test-coverage:
	go test ./... -coverpkg=./... -coverprofile="$(COVERAGE_FILE)" -count=1
	@coverage=$$(go tool cover -func="$(COVERAGE_FILE)" | awk '/^total:/ {gsub(/%/, "", $$3); print $$3}'); \
	echo "total statement coverage: $${coverage}% (minimum $(COVERAGE_MIN)%)"; \
	awk -v coverage="$${coverage}" -v minimum="$(COVERAGE_MIN)" 'BEGIN { if (coverage + 0 < minimum + 0) exit 1 }'
