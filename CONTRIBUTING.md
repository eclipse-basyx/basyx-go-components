# Contributing to BaSyx Go Components

Thanks for your interest in this project. BaSyx Go Components is part of
[Eclipse BaSyx](https://projects.eclipse.org/projects/dt.basyx).

## Eclipse Contributor Agreement

Before your contribution can be accepted, you need to sign the
[Eclipse Contributor Agreement (ECA)](https://www.eclipse.org/legal/eca/).
Sign it with the same email address that you use as the author of your
commits. The `eclipsefdn/eca` check on each pull request verifies this.

## Running the Checks Locally

Run the linter and the tests of the packages you changed before you open a
pull request:

```bash
bash scripts/lint.sh
go test ./internal/<package>
go test -v ./internal/<component>/integration_tests
```

The integration tests start their dependencies with Docker Compose, so run
them one component at a time. See
[docu/developer/linter.md](docu/developer/linter.md) for the linter version
and the project rules it enforces, and
[docu/developer/integration_tests.md](docu/developer/integration_tests.md) for
the integration tests.

## Code

- Add or update GoDoc comments for all exported code.
- Cover new features with integration tests.
- Document public APIs in the OpenAPI YAML files under `cmd/<service>/`.
- Change the database schema only through a new patch under
  `database/patches/`. `database/base.sql` and released patches are not
  changed.

## Changelog

Add a changelog fragment for every notable user-visible or security-related
change. Open a draft pull request to get its number, install the CI version
with `go install github.com/miniscruff/changie@v1.26.0`, then run
`changie new`.

Do not edit `CHANGELOG.md` directly. It is generated from the reviewed files
under `.changes/` during a release.

## Licensing

The code is licensed under the [MIT License](LICENSE), see
[NOTICE.md](NOTICE.md).

The repository follows the [REUSE](https://reuse.software/) specification.
New source files (Go, SQL, shell, Python, Dockerfiles) need the license header
of the repository; copy it from a neighboring file. Markdown, YAML, JSON and
other data files are covered by [REUSE.toml](REUSE.toml). Content that is not
written for this project needs its own entry in REUSE.toml and in
NOTICE.md. Check it with:

```bash
pip install reuse
reuse lint
```

## Dependencies

Every third-party dependency has to be cleared through the Eclipse
Foundation's intellectual property process and listed in
[NOTICE.md](NOTICE.md). Discuss a new dependency in an issue before you add
it.

## Pull Requests

1. Open an issue for larger changes so the approach can be discussed first.
2. Create a feature branch (in your fork, or in this repository if you are a
   committer).
3. Write commit messages with a short subject in the imperative mood ("Add
   …", "Fix …") and use the body to explain why the change is needed.
4. Open a pull request against `main` and link the related issue.
5. Make sure the CI, REUSE and ECA checks pass.

## Reporting Security Issues

Do not report vulnerabilities in public issues. Follow [SECURITY.md](SECURITY.md)
instead.

## Questions

Open an [issue](https://github.com/eclipse-basyx/basyx-go-components/issues) if
you have a question or want to discuss a change.
