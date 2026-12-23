# Models: what the models cost

The Console's Models page shows every chat model Mister Morph has a price for, and what one request
would cost on each. It opens from Usage (the Models button in its bar) at
`/e/<agent>/models`, and its back arrow returns to Usage.

## What is on the page

- **The request to price.** A dropdown of three workloads (a chat turn, an agent run, a long
  document) beside three faders: input tokens (1k to 1M) and output tokens (100 to 100k), both on
  logarithmic scales, and the share of the input read from cache. The dropdown reads *Custom* when
  the faders are at no workload's request. Everything below prices this request.
- **Which models.** A dropdown of generations, *Latest* (the default) or *Every generation*, each
  with its number of models, beside a search by model or provider name. The providers have a row of
  their own under them, whatever the window's width: the seven with the most models have a colour of
  their own; the rest share one as *Others*. The provider chips are the map's legend, and count the
  models of the chosen generations.

  In a wide window the two dropdowns are as wide as each other, so that the faders and the search
  beside them start at the same place; where the three faders do not fit beside the workload, they
  go under it. In a narrow one (900 or less) the workload takes the row over the faders, and the
  generations and the search share a row or, on a phone, take one each.
- **The model looked at**, beside the map: what the request costs on it, split into fresh input,
  input from cache and output, its context window, and its rank by cost among the chosen
  generations. Until a model is pressed it is the dearest of them.
- **The price map.** Each model is a dot: input price across, output price up, both per 1M tokens on
  logarithmic scales. Dashed lines join the model looked at to both axes, where its two prices are
  written. Models the filter leaves out stay on the map, faint.
- **The list**, by what the request costs (or by input price, output price or context window):
  each row a bar of the cost in its three parts, how many times the cheapest it is, its prices
  and its context window. Every row shows, and the list scrolls with the page. When the filter
  leaves out the model looked at, its row is pinned over the list.

## How a request is priced

`lib/core/models-library.js` does the arithmetic:

- the input not read from cache is billed at the input rate, the rest at the cached rate, the
  output at the output rate;
- a model with no cached rate does not cache: all of its input is at the input rate;
- a model whose price grows with a request's input (GPT-6.2 Astra doubles past 272k tokens) is
  billed at the tier the request's input falls in. The map draws it at those rates, with a hollow
  ring where it stood, and the note under the cost says which rates apply and where they change.

Cache writes are not priced: what a request writes to a cache depends on what was cached before
it, which the page does not ask.

The list's bars are on a logarithmic scale: the cheapest models cost hundreds of times less than the
dearest and would not show on a linear one. A bar twice as long is not twice the cost; the number
beside it says how many times the cheapest it is.

## Where the data comes from

`GET /models/library` (`internal/modelslibrary`) joins three things:

| What | From |
|---|---|
| Prices per 1M tokens, and tiers | The pricing catalog the usage totals use: uniai's, or the file `llm.pricing_file` names |
| Context window | `llm/model_context_windows.yaml` |
| Latest generation | `llm/model_latest.yaml` |

A model with no input or no output price is left out, and so are image models (they are priced
by text and image tokens, not comparable on these axes).

The latest generation is kept by hand: for each provider, the newest release of each line it
sells. The pricing catalog does not say which models are current, and model names are too
irregular for a rule (the current Terra is `gpt-6.1-terra` while Astra and Sol are at 6.2). It is
updated with each uniai bump, as the context windows are (`AGENTS.md`, Model Catalogs).

Prices come from the catalog compiled into this version of `morph` (or `llm.pricing_file`), not live network fetches.

## Tests

- `lib/core/models-library.test.mjs`: the pricing, the tiers, the filter, the ranks and the scales.
- `tests/models-page.test.tsx`: the way in and back, the default generation, the workload and
  generation dropdowns (and *Custom*), tiers on the map, the provider and search filters, sorting,
  the pinned row, the list in the page's scroll, the phone layout, a failed load.
- `internal/modelslibrary`: the join, and that every model named as latest is priced.
