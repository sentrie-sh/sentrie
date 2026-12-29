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
