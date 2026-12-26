# Contributing to Heracles

Thank you for your interest in Heracles.

## License of contributions

Heracles is licensed under the GNU Affero General Public License, version 3 or later (see `LICENSE`).
By submitting a contribution, you agree that it is licensed under the same terms, and you confirm that you
have the right to submit it under them.

## How to contribute

1. Open an issue first for anything beyond a small fix, so the change can be discussed before you write it.
2. Work on a branch, and open a pull request against `main`.
3. Follow the development rules in `AGENTS.md`; they hold for people and for coding agents.
4. Run the quality gate before pushing, the script of each language you changed and the one of the
   repository, as described in `docs/quality.md`:

   ```bash
   bash scripts/go-quality.sh
   bash scripts/python-quality.sh
   bash scripts/typescript-quality.sh
   bash scripts/proto-quality.sh
   bash scripts/repo-quality.sh
   ```

   A pull request can be merged only when the `quality` check is green.
5. Add tests with every change in behavior, and keep the documentation under `docs/` in step with the code.
   Code, comments and documentation are written in English.
