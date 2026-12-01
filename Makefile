GO ?= go

.PHONY: all test eval

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 评测治理四键对照审计：生成 2000 条/200 用户示例集，
# 封存参考答案、过入口闸门、跑四组划分键并写出 artifacts/eval/。
eval:
	$(GO) run ./cmd/evalaudit --out artifacts/eval
