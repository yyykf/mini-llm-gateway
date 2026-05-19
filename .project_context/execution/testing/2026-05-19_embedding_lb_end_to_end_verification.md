# Task Summary

## Task Goal

Verify the local embedding load-balancing path from `llm-gateway` to two `new-api` instances using an existing unrestricted New API token.

## Execution Steps

1. Directly called `http://localhost:18990/v1/embeddings` with model `emb-via-newapi-18990`.
2. Directly called `http://localhost:18991/v1/embeddings` with model `emb-via-newapi-18991`.
3. Confirmed both direct New API calls returned embedding responses:
   - `object=list`
   - `model=text-embedding-ada-002`
   - `embedding_dim=1536`
4. Found existing gateway processes on ports `8080` and `18080`; `18080` rejected the test key with `invalid_api_key`.
5. Started a temporary gateway on `18081` using the existing embedding LB config with only the listen port changed.
6. Sent one single end-to-end request through `http://localhost:18081/v1/embeddings`.
7. Sent 20 additional end-to-end requests through the same gateway.
8. Queried both New API MySQL `logs` tables and the gateway `/metrics` endpoint.
9. Stopped the temporary gateway and removed the temporary config file.

## Key Decisions

1. Did not modify or stop existing gateway processes on `8080` or `18080`.
2. Reused the same New API token for both upstream deployments, as requested.
3. Did not persist the temporary `18081` gateway config because it was only needed to avoid a local port collision.
4. Did not store the New API token in this execution record.

## Result Summary

The embedding load-balancing path is working.

Direct New API verification passed:

- `18990` returned a valid 1536-dimension embedding response.
- `18991` returned a valid 1536-dimension embedding response.

Gateway verification passed:

- Single end-to-end request through `18081` returned HTTP 200.
- 20 batch requests through `18081` all returned HTTP 200.
- New API log counts increased on both sides:
  - `emb-via-newapi-18990`: 4 -> 13
  - `emb-via-newapi-18991`: 4 -> 15
- Gateway metrics showed both deployments consumed prompt tokens:
  - `newapi-emb-18990`
  - `newapi-emb-18991`

Observed gateway distribution for the 20 batch requests was 9 vs 11 across the two New API instances, which is sufficient to prove both deployment selection and routing are active.
