# What does this PR change?

## Why is it needed?
<!-- Link the issue/discussion this follows, or explain why none exists. -->

## How was it tested?
Explain briefly how and what you tested.

## Change type
- [ ] Editorial (docs/comments only, no behavior change)
- [ ] Additive (new field/resource type/flag, no breaking change)
- [ ] Breaking (changes the shape or semantics of existing output)

## Checklist
- [ ] I linked the relevant issue/discussion (or explained why none exists)
- [ ] I kept scope focused and avoided unrelated changes
- [ ] I added/updated tests (if applicable)
- [ ] I updated docs/examples (if applicable)
- [ ] I ran formatting/linking/tools used by this repo (if applicable)
- [ ] I MUST NOT include real production data (IPs, hostnames,
  credentials, serial numbers etc.) in code, tests, or docs
- [ ] `go vet ./...` pass clean
- [ ] `go build ./...` pass clean
- [ ] `go test ./...` pass clean including the `TDP_INCLUDE_UNTRACKED=1 go test -count=1 ./internal/policies/testdatapolicy` [test data policy](docs/policies/OSIRIS-PRODUCER-TEST-DATA-POLICY.md)
  check on every example address, name and credential I added
- [ ] `./scripts/validate_golden.sh`: all golden documents pass clean
  the canonical CLI at the strict profile.
- [ ] I updated the affected producer's `CHANGELOG.md` and the root
      `CHANGELOG.md` (if behavior changed)
- [ ] I bumped `generatorVersion` in the producer source to match the
      `CHANGELOG.md` entry (if this is a release-bound change)
- [ ] Commit messages follow Conventional Commits (`feat`, `fix`, `docs`,
      `chore`, `test`, `refactor`)

## Breaking changes
<!-- If none, write "None". Otherwise describe what consumers must change. -->
