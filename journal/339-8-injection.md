# 339-8-injection

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-31 15:15 - Keep outside text from changing output and modules
- The user asked to tackle injection attacks after the review of the git client. Eighth branch of the stack, cut from `339-7-git-port` (#359), because it uses `xerr.Excerpt` from there.
- Tried hostile facts against the built binary. Two things work for an attacker who controls a string or an object in the facts or in a dataset:
  - `exec` prints values and error details as they are. A name with a line break and `\x1b[2J` clears the screen and prints a line that looks like the result of another rule.
  - An object with the key `__proto__` reaches JavaScript modules. A module that copies it with `Object.assign` or a deep merge gets an object that inherits what the attacker put there, such as `admin: true`. It ends with the call, since every call has a fresh VM.
- Plan: print only text that cannot change the terminal, and take the two ways to an object's prototype out of the VMs.

### 15:55 - Both gaps closed
- Table output, warnings and the final error go through `xerr.Excerpt`, without cutting values. Escaping as `\x1b` was the alternative. It would also change harmless values, since a backslash then needs escaping.
- JSON output and the log keep every value. They write what `encoding/json` leaves alone, such as U+009B and the marks that reverse text, as `\u` escapes.
- In the VMs, `__proto__` is a name like any other, and `Object.prototype` takes no new properties. Refusing such keys in facts was the alternative, but `constructor` is a fair key in data and leads to the same place.
- Not done: freezing all built-in prototypes. A module that adds to `Array.prototype` works today, and assigning `toString` to an object would fail.
- Checked and left as they are: refs, paths and tokens of the ports (the runfile and `net/http` refuse line breaks), HTTP answers (JSON with its content type), no shell, no templates.

### 16:25 - Review of the injection fixes
- The guard in the VMs held against 14 documents and 13 ways to copy or merge.
- An error can have several lines, and one of them can come from a fact that it quotes. Every line after the first now starts with `  | `, so none looks like output of its own.
- `fmt` printed file names and source as they are, and a pack can bring both. Fixed. Its diff keeps tabs and CRLF, so that it still applies to ordinary files.
- Four parts of the fix had no test that fails without them. Added.
- A careless merge can also overwrite methods that `Object.prototype` already has. That makes calls fail, and grants nothing by itself. Left as is and named in the PR.

### 16:50 - Characters that only look dangerous
- `unicode.IsPrint` refuses the no-break and the CJK space and the two joiners that Persian and emoji use. A diff with one of them no longer applied. `xerr.IsHarmless` accepts them, for all output.

### 17:10 - An issue of its own
- The user asked for an issue: #361. Both attacks work on `main` too, so they are older than #339. The PR now closes #361 instead of updating #339. The branch keeps its name.
- Open in the issue: whether a request with the same key twice in its facts should fail.

### 15:37 - Facts follow the rules of data (by the clock; the times above, from 15:55 on, were estimates and run ahead)
- The user decided that a request with the same key twice in its facts fails. The reason goes further: facts and data are both input to a policy, only through different ports. A fact belongs to a single run, and data is handled by the runtime. So they share one decoder now, `decodeJSON` in `loader`.
- That also refuses invalid UTF-8 and content after the document in facts. The second was marked as provisional in a test since #115.
- The decision endpoint matched `facts` in any case and merged several of them, so `"FACTS"` beside `"facts"` was the same trick one level up. A single one in any case still works, two are an error.
- The endpoint says now what is wrong with the JSON, as the data listener does. The body is the caller's own.

### 15:44 - The facts change moved out
- At the user's request, reading facts with the rules of data has its own issue (#362), branch (`362-facts-like-data`) and PR (#363). It is reverted here. Its journal has the entry above too.
