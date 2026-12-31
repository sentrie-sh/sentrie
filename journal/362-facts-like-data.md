# Journal: 362-facts-like-data

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-31 15:41 - Facts follow the rules of data
- The user decided that a request with the same key twice in its facts fails. The reason goes further: facts and data are both input to a policy, only through different ports. A fact belongs to a single run, and data is handled by the runtime. So they share one decoder now, `decodeJSON` in `loader`.
- That also refuses invalid UTF-8 and content after the document in facts. The second was marked as provisional in a test since #115.
- The decision endpoint matched `facts` in any case and merged several of them, so `"FACTS"` beside `"facts"` was the same trick one level up. A single one in any case still works, two are an error.
- The endpoint says now what is wrong with the JSON, as the data listener does. The body is the caller's own.
- This began as a commit in #360. The user asked for an issue, a branch and a PR of its own. It needs nothing from #360, so it is based on #359, beside it.

### 15:46 - Review
- The strict decoder refuses a fourth thing that nobody had named: a lone surrogate escape such as `\ud800`. Real callers can send it, since `JSON.stringify` writes it for a string cut inside an emoji. It stays an error: `encoding/json` turned both `\ud800` and `\ud801` into U+FFFD, so two keys became one. Data had the same rule already.
- Two parts had no test that would fail without them: the cut of a long error, and a body that breaks off after a complete document.
- The reviewer compared `strings.EqualFold` with the matching of `encoding/json` for 5.6 million names and found no difference. Reading twice costs most for a body with many names: at 1 MiB a request goes from 23 to 40 ms and from 18 to 54 MiB allocated.
