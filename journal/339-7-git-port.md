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

### 13:52 - The git port works against GitHub and a local server
- `ports/git.go` runs `init`, `ls-remote`, `fetch`, `rev-parse`, `ls-tree` and `cat-file`, each in the temporary repository of the load. With the kept commit only the first two run.
- A load of a new commit from GitHub took about 3s here, so the 5s default of https ports was too tight. The default for git is 30s.
- `ref = "main"` is looked up as `refs/heads/main` and `refs/tags/main`. If both exist the load fails: `git fetch` alone would take the tag, so whoever can create a tag could replace the data.
- Killing git leaves `git-remote-http` running if the source hangs. A process group would need code per platform; `http.lowSpeedTime` makes it end by itself on all of them.
- Each bind loads on its own, so two files of a repository can come from different commits for a moment. Sharing one load per port would need a store that delivers several binds at once. Left out and documented.
- Tried live with a repository that changed under a running `serve`: new commits arrive, a commit whose file has the wrong type leaves the last good value, and the next good commit replaces it.

### 14:02 - Review of the git port
- A source that kept sending after the timeout went on being downloaded, since killing git leaves `git-remote-http` alive, and `http.lowSpeedTime` only covers a silent source. `killTree` now kills the process group on Unix. That needs a file per platform after all. On Windows the problem stays, and the graph node says so.
- With `http_proxy` set, git sent the credentials for a loopback `http://` source to the proxy. Go's own rules skip loopback, git's do not. Proxy variables now reach git only for `https`.
- Stopping `serve` during a load left the temporary directory behind, because nothing waited for the loaders. `serve` now cancels them and waits, on every way out.

### 14:20 - Tests of the git port
- The tests run a real `git http-backend` behind `net/http/cgi`, with a front that can refuse, redirect, trickle or hang. They need `git`, which CI has.
- About 90 mutations. The survivors are settings that only matter on a machine set up differently (`GIT_CONFIG_NOSYSTEM`, `gc.auto`) or on Windows (`lowSpeedTime`, `WaitDelay`).
- A SHA-256 repository does not load: the temporary one is always SHA-1. Documented instead of supported.
