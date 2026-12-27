# Credits: co-contributors

Credits (Settings › Credits, and `morph credits`) names three groups: the code's
contributors, the open source projects the product ships with, and **co-contributors**: people
whose requests were accepted and built. A co-contributor did not necessarily write any code: the
group's name and its place apart from Contributors say so in the Console, and the CLI adds a line.

## Where it shows

- **Credits** has one row, "Co-contributors"; pressing it opens the wall. The row is absent while
  the list is empty.
- **The wall** (`/settings/credits/co-contributors`) is a page of its own: one tile per person
  with the number of their accepted requests. Its order is the reader's choice, kept on the device:
  most requests (the default), name, or when a person's first request was accepted, oldest or
  newest first. People who tie are in name order.
- **A person** (`/settings/credits/co-contributors/<id>`): on wide windows, a detail panel to the
  right of the wall (like the Contacts panel); on phones, a sub-page with Back to the wall. It lists
  the person's requests, newest first: each shows its summary sentence and a link to the commit that
  first built it. A request whose first commit is not verified yet has no link.

An address that names no one opens the wall; another page name under Credits opens Credits.

## The data

Everything comes from `assets/credits/data.json`, embedded in the binary and served by
`GET /api/settings/credits`. There is no account, database or lookup at run time.

```json
"co_contributors": [
  {
    "id": "ada",
    "name": "Ada",
    "link": "https://github.com/ada",
    "consent": true,
    "requests": [
      {
        "id": "proxy",
        "summary": "Set an HTTP or SOCKS5 proxy for the app's connections.",
        "scope": "Desktop",
        "accepted_at": "2026-10-02",
        "attribution": { "status": "public", "source": "https://github.com/quailyquaily/mistermorph/issues/1" },
        "first_implementation": { "status": "verified", "sha": "<40 hex digits>" },
        "merge_sha": "<40 hex digits>",
        "follow_ups": ["<40 hex digits>"]
      }
    ]
  }
]
```

| Field | Rule |
| --- | --- |
| `id` | Stable, unique among co-contributors; it is the person's address. |
| `name`, `link`, `image` | The name, link and optional `https` avatar/logo URL agreed to show. `link` is optional and must be `https`; a single-segment GitHub profile link (`https://github.com/<handle>`) derives the profile image when `image` is omitted, whereas a repository link does not borrow its owner's portrait. |
| `consent` | Must be `true`. The file does not load otherwise. |
| `requests[].id` | Stable, unique within the person. |
| `summary` | One sentence saying what was asked for. |
| `scope` | Where it applies (a platform or a part of the product). The CLI prints it; the Console does not. |
| `accepted_at` | The day a maintainer accepted the request, `YYYY-MM-DD`. The wall's date orders use the earliest one. |
| `attribution` | `public` with the `https` address of the issue, pull request or discussion, or `maintainer_verified` with no source. |
| `first_implementation` | `verified` with the full SHA of the first commit that built the whole scope, or `pending` with no SHA. |
| `merge_sha`, `follow_ups` | Optional full SHAs: the merge into the main branch, and later commits that extended the same request. The CLI lists follow-ups; the Console links the first commit only. |

Commit links are made from the repository's address and the SHA.

## Rules for an entry

- **Accepted means built.** List a request only when a maintainer has confirmed that it was
  worth doing and that what is on the main branch is what was asked for. A plan or a discussion
  is not a delivered request.
- **Do not infer who asked from who committed.** Attribution comes from a public thread or from
  a maintainer who verified private feedback.
- **Fix the scope first, then find the commit.** The first implementation is the earliest commit
  that fully builds that scope. An earlier build on another platform, a refactor or a fix is a
  different commit and, at most, a follow-up. A build that came before the request was not caused
  by it.
- **Never guess a SHA.** Until the first commit is confirmed, use `pending`: the request still
  shows, without a commit link.
- **Only people who agreed.** Get the person's agreement to the name, the link (and so the
  profile image) and the summaries before adding them. Nothing about a person who has not agreed belongs
  in this repository: no draft entry, no private message, no email, no internal link. The
  decoder rejects fields it does not know, which keeps such notes out of the file.
- **Removal has limits.** Removing an entry takes it out of later releases. Releases already
  published and the Git history keep it.
