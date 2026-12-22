# Contributing

Thank you for helping to improve cloud-ipam. Please
[open an issue](https://github.com/Nevana/cloudipam/issues/new/choose): it is
the way to report a bug, suggest a feature or ask a question.

The project does not take pull requests from outside. Only collaborators can
open them.

## A good issue

- Search the [existing issues](https://github.com/Nevana/cloudipam/issues) first.
- One topic per issue. The forms ask for what is needed.
- For a bug: the version, the steps, what you expected and what you got.
- For a feature: the problem you have, not only the solution you have in mind.
- Remove secrets, tokens and internal hostnames from logs and screenshots.

Report vulnerabilities as described in [SECURITY.md](SECURITY.md), not in a
public issue. Everyone taking part follows the
[Code of Conduct](CODE_OF_CONDUCT.md).

## Your own changes

The [GNU AGPL-3.0](LICENSE) lets you change cloud-ipam and run your own version
under its terms. [Development](docs/contributing/development.md) shows how to
build and run it, and [Tests](docs/contributing/testing.md) how to check it.

## For collaborators

1. Pick or open an issue. Planned work lives there.
2. Make one logical change per commit. Commits follow
   [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/)
   (`make lint-commits` checks them) and mark breaking changes with `!`.
3. Run `make lint` and the tests that match your change.
4. Open a pull request. The template lists the checks.

Rules the code relies on, such as keeping the address rules in the database and
updating `api/openapi.yaml` with every API change, are in
[Development](docs/contributing/development.md#rules-the-code-relies-on).
