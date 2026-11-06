# Contributing to keepledger

Thanks for your interest in keepledger.

## License of contributions

keepledger is licensed under the GNU Affero General Public License v3.0 or later. By contributing, you agree that your contribution is licensed under the same terms (AGPL-3.0-or-later).

## Developer Certificate of Origin

Every commit must be signed off, certifying the [Developer Certificate of Origin](https://developercertificate.org/): that you wrote the change, or otherwise have the right to submit it under the project's license. Add the sign-off with `git commit -s`, which appends:

```
Signed-off-by: Your Name <you@example.com>
```

There is no contributor license agreement. Each contributor keeps the copyright to their work, so the project can't be relicensed as closed source without their agreement.

## Guidelines

- Add `SPDX-License-Identifier: AGPL-3.0-or-later` at the top of new source files.
- Never commit real financial data. Test fixtures must be synthetic or fully anonymized.
- Never commit secrets, keys, tokens or databases.
- Run `gofmt` and the tests before sending a change.
- Keep the scope on record keeping. Budgeting features won't be accepted.
