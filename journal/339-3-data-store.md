# 339-3-data-store

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 13:47 - Pick up the store and readiness of #339
- Third branch of the stack for #339, cut from `339-2-data-declarations` (#353). It completes layer 2 of the issue's plan.
- Scope: the versioned store, one pinned version per decision, the effect of `max_age`, `unknown` for data that is not ready, versions in traces, typed lets checked once per version, readiness in `/health/deep`, and `serve` starting without a value.
- Left for the port and push layers: binds, deliveries, and structural sharing inside a dataset, which only `PATCH` needs.
