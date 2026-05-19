# Task Summary

## Task Goal

Prepare a local `llm-gateway` configuration for testing embedding load balancing across two local `new-api` instances.

## Execution Steps

1. Added `configs/config.embedding-lb.yaml`.
2. Configured a single public gateway model alias:
   - `embedding-lb-test`
3. Configured two equal-weight embedding deployments:
   - `newapi-emb-18990` -> `http://localhost:18990/v1/` -> `emb-via-newapi-18990`
   - `newapi-emb-18991` -> `http://localhost:18991/v1/` -> `emb-via-newapi-18991`
4. Kept all runtime secrets as environment variables:
   - `GW_KEY_EMBEDDING_LB`
   - `NEW_API_KEY_18990`
   - `NEW_API_KEY_18991`
5. Temporarily added a config loader test for the new YAML, ran it, and removed the temporary test file.

## Key Decisions

1. The gateway exposes only `embedding-lb-test` to callers.
2. The gateway deployment layer rewrites that alias to the per-instance New API model aliases.
3. `provider: azure_openai` is reused because the current gateway adapter implements the OpenAI-compatible embeddings path and request body model replacement needed for this test.
4. The config uses `localhost` because the gateway is expected to run directly on the host. If the gateway runs inside Docker, use `host.docker.internal` instead.

## Result Summary

The local config is ready at `configs/config.embedding-lb.yaml`.

Verification passed:

- `go test ./internal/config -run TestLoadEmbeddingLBConfigFile -count=1`
