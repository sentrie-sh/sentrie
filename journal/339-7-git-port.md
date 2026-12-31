# 339-7-git-port

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-31 13:46 - Load data from git
- Seventh branch of the stack for #339, cut from `339-6-push-port` (#357). It is layer 5, the last of the issue's plan.
- `adapter = "git"` makes a port that loads files from a branch or tag of a git repository.
- Decisions:
  - It runs the `git` command, as the Go toolchain does. A git library in Go would add a dozen or more packages, among them SSH and OpenPGP, for one optional adapter. The cost: a machine whose runfile has a bind on a git port needs `git`.
  - Every load stands alone. It asks the source for the ref's commit, and only if that moved does it fetch, into a temporary directory that it then removes. So nothing grows on disk while `serve` runs, and nothing is left to repair after a crash.
  - Only the file that is asked for is downloaded (`--depth=1 --filter=blob:none`).
  - `git` sees none of the machine's git configuration, credential helpers or `.netrc`. What Sentrie sends to a source is in the runfile, as with the other ports.
  - `https://` only, with `http://` for loopback, as on an https port. SSH would need keys and known hosts in the runfile.
  - `auth` gets a `basic` form, since GitHub and GitLab take a token only as a password.
  - The version is the commit.
