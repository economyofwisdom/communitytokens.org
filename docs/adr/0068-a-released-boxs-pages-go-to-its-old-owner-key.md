# 0068. A released box's showcase pages go to its old owner key

## Status

Accepted by Sev, 2026-12-25

## Context

A page on `/showcase` belongs to the key that published it: a box's owner key
publishes as `box:<name>`, a vouched consumer key as `key:<id>`. `admin
release-name` deletes a box so its name can be enrolled again, by the same
person or by someone else. Ownership written as a name follows the name to its
next holder, and the pages are the work of the person who published them.

Pull request #365 removed eviction on purpose, so a published page stays up.

Sev ruled on 25 December 2026, when asked who should control a released box's
pages: "The original author can update their work."

## Decision

- `ReleaseBox` moves the box's pages from `box:<name>` to `key:<id>` of the
  owner key the box had, in the transaction that deletes the box.
- That key is an ordinary key from then on. It updates the pages under the rule
  for every consumer key: it needs a vouch that counts.
- The pages of a box with no owner key move to `released:<name>`, which matches
  no caller, so they stay up as they are.
- `POST /api/showcase` checks the key before it reads the page, and again once
  the page has arrived, and saves under what the key holds at that moment.

## Consequences

- Every page stays published, with its credits as they were. A credit links to
  `/hero/<name>`, so it shows whoever holds the name.
- A person who enrolls the same name again gets a new owner key. To update the
  old pages they use the old key, with a vouch.
- The next holder of a name publishes under slugs of their own. A slug the
  former holder used answers 403.

## Options turned down

- **Freezing the pages.** The author could no longer correct or update them.
- **Deleting the pages on release.** It takes published work down, which #365
  ruled out.
