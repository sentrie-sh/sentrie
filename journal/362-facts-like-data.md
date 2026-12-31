# Journal: 362-facts-like-data

## Binaek Sarkar (binaek89@gmail.com)

### 2026-12-31 15:41 - Facts follow the rules of data
- The user decided that a request with the same key twice in its facts fails. The reason goes further: facts and data are both input to a policy, only through different ports. A fact belongs to a single run, and data is handled by the runtime. So they share one decoder now, `decodeJSON` in `loader`.
- That also refuses invalid UTF-8 and content after the document in facts. The second was marked as provisional in a test since #115.
- The decision endpoint matched `facts` in any case and merged several of them, so `"FACTS"` beside `"facts"` was the same trick one level up. A single one in any case still works, two are an error.
- The endpoint says now what is wrong with the JSON, as the data listener does. The body is the caller's own.
- This began as a commit in #360. The user asked for an issue, a branch and a PR of its own. It needs nothing from #360, so it is based on #359, beside it.
