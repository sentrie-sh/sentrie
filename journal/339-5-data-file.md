# 339-5-data-file

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-29 15:15 - Supply data to exec and bench from a file
- Fifth branch of the stack for #339, cut from `339-4-https-port` (#355). The issue does not mention it. The user asked how `exec` gets data that is pushed, since nothing can push to a command that exits, and approved this proposal.
- `--data-file <file>` on `exec` and `bench`, like `--fact-file`: a JSON object from full names of declarations to values.
- Decisions:
  - It wins over the default and over a bind. A bind whose data is all in the file is not loaded, so its source can be unreachable and its token unset.
  - It works without a runfile.
  - Its values never go stale, like a default. A long `bench` run must not fail because of the file's age.
  - Traces show the bind `data-file` and the SHA-256 of the file. A runfile may therefore not use that name for a bind.
  - `serve` does not have it. There, data is pushed or loaded, and a file would be a second way to set it.
- Left for the push layer: `exec` and `bench` treat a push bind as one that did not load.

### 15:16 - The flag, and exact numbers in data
- `DataDelivery.Fixed` marks values that never go stale. The rest reuses the store's checks.
- Found while testing: data was decoded without `UseNumber`, unlike facts since #261. `9007199254740993` in a data list did not match the same number in a fact, so a deny list would miss that user. Fixed in `DecodeDataJSON`, which covers default files, loaded data and `--data-file`. It has its own commit, because `main` has the bug too.

### 15:22 - Review of the data file
- `bench` decoded facts without `UseNumber`, so once data was exact it disagreed with `exec` on large integers. Both now use `decodeFacts`.
- The file is read with `encoding/json/v2`, which rejects a name that occurs twice. Version 1 would silently keep the last value.
- `exec` and `bench` no longer warn that data goes stale between two loads: they load once.
- Exact integers have two effects that facts already had: one beyond 2^53 - 1 fails a call that passes it to a TypeScript module, and `+` past 64 bits is an overflow error. Both fail closed.

### 15:25 - Data file approved
- The review approved it and the full gate passes. Two commits: the flag, then the exact numbers.
