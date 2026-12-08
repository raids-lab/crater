.PHONY: install dev build format test

install:
	pnpm install

dev:
	pnpm dev

build:
	pnpm build

test:
	node --import tsx --test src/tools/registry.test.ts src/routes/chat.test.ts src/routes/execution-*.test.ts src/model-context.test.ts src/prompts/capability-scenarios.test.ts

format:
	pnpm format
