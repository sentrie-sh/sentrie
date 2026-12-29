# 339-1-runfile

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 11:18 - Pick up layer 1 of #339
- Bottom layer of the stack for #339. Cut from `337-1-pack-describe` (#347) instead of `main`, because both change the validate pipeline in `cmd/validate.go`. It is rebased onto `main` once #347 merges.
- Scope: the `sentrie.run.toml` loader, `--run` and `SENTRIE_RUN`, file then env then flag precedence, and `[capabilities]` replacing the JSON capabilities file, with default deny, `--dev-capabilities` and the `env` grant.
- Left for later layers: data declarations, the store, ports and binds. `[serve]` belongs to #39.
- Decision by the user: `sentrie pack describe` is exempt from the default deny. It is informational and evaluates no rule, so it describes any valid pack without a runfile.
