# Go rewrite (done)

Jean's backend is Go, and the desktop shell is [MyGo](https://mygo.run). The rewrite replaced the earlier backend and desktop shell. It kept the command names, argument and payload shapes, event names, and the data directory (`com.jean.desktop`). Users keep their projects, sessions, and preferences.

- Architecture, package layout, package rules, and the desktop command contract: `docs/developer/architecture-guide.md` → "Go Backend".
- Decisions made during the rewrite, with the reason and the evidence for each: `docs/go-rewrite/decisions.tsv`.
