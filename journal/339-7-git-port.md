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

### 15:05 - A git client of our own instead of the git command
- The user turned down the dependency on an installed `git`: a security product must not rely on what a machine happens to have. This replaces the decision of 13:46.
- Looked at go-git v5.19.5 (v6 is a beta). Its transport alone links in about nine modules, and it has 14 published advisories, nine of them from 2026. Several let a hostile server crash or exhaust the client. It covers far more than is needed here, such as worktrees, indexes and SSH.
- `ports/git_client.go` uses the standard library only. It speaks version 2 of the protocol over HTTP: ask for the refs, fetch a commit with its directories, fetch one file. Version 2 lets the source filter refs and accept any object id, so version 0 is not supported.
- What makes a small client safe here: every object is stored under the hash of its content, so a wrong answer can only fail. Every announced size is charged to a budget before memory is reserved.
- `killTree`, the temporary directories, `Loader.Wait` and the list of environment variables are gone with the command. So are the problems on Windows, and SHA-256 repositories now load.
- A load of a new commit from GitHub takes 1 to 3s, against about 3s with the command. The default timeout stays at 30s.

### 15:25 - Review of the git client
- A pack of 3 MB with many tiny objects raised memory to about 1 GB, past the budget of 64 MiB. Each object now counts 512 bytes besides its content, and one zlib reader serves the whole pack.
- A source could repeat a ref without end and fill the list. A ref that comes twice is now an error.
- Error texts of a source went to the terminal as they came, with control characters. `shorten` replaces what cannot be printed.
- Directories with the mode `040000`, which old tools wrote, now load, as they do with git.
- git looks for signs of a forged SHA-1 collision and this client does not. Left so: only someone who can write to the repository could use one, and they can change the file anyway.
- GitLab answers an address without `.git` with a redirect, which is not followed. Documented.

### 15:45 - Second review of the git client
- The tree id in a commit was used in an error before anything checked that it is an id. It is refused as malformed now, like the id of a ref.
- Type errors quoted strings of the data as they were, on every adapter, so a dataset could change the terminal of `exec`. `shorten` in `runtime/data_store.go` takes out what cannot be printed. Its own commit, since it is older than this branch.

### 16:00 - One function for foreign text in errors
- JSON errors could hold a 10 MB number or name, on every adapter. That made the third place that cuts and cleans text, so it is one function now, `xerr.Excerpt`, for `DecodeDataJSON`, type errors and the texts of a git source.

### 16:20 - Checkpoint
- git itself keeps each ref once: a loose and a packed one of the same name come out as one line. Only a damaged `packed-refs` lists one twice, with commits that can differ, and `git fsck` reports it. So the error for a repeated ref stays.
- The user asked for checkpoints, so this is pushed unfinished. The tests of the changed packages pass. Still open: the rest of the git tests, a look at every way to inject text (terminal output, `__proto__` in JavaScript modules), lint and the race detector.

### 15:35 - The tests are done
- The times of the entries from 15:25 on were guesses and too late. They were written between 14:55 and 15:15.
- The tests cover crafted answers of a source, with three fuzz targets, and compare a real packed repository with git object by object. All 91 mutations of `git.go` and `git_client.go` are caught.
- They found that a refusal before the version line, such as "Repository not found.", came out as "did not answer like a git repository". A timeout there did too. Only a malformed or cut off answer says that now.
