# Rules

- This is a systems utility: prioritize correctness.
- Prevent hangs, leaks, and unintended data loss.
- Handle all edge cases and weak points.
- Keep startup fast and changes minimal.
- Use Go for the utility and tests.
- Verify code changes on Linux and macOS.
- Always use subagents to review edge cases and errors.
- Reproduce findings and add regression tests.
- Keep coverage high and test all meaningful, testable behavior in `detach.go`.
- Never weaken tests or coverage checks.
- Preserve documented behavior and existing code style.
- Commit each completed atomic change after relevant checks and tests pass.
- Use short, single-line commit messages.

## Make commands

- `make build`: Build a binary with its version taken from Git for manual checks. Set `GOOS` and `GOARCH` to cross-compile.
- `make tests`: Run tests during development.
- `make` or `make coverage`: Build the utility, run tests, and generate the full coverage report.
