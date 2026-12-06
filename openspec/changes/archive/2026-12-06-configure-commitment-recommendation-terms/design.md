## Context

Both APIs accept `ONE_YEAR` and `THREE_YEARS`. Use the SDK enums for those
values and for the three upfront payment options. AWS supplies the savings,
cost, and quantity values.

## Decisions

- The host reads `FINFOCUS_AWS_CE_COMMITMENT_TERMS` and
  `FINFOCUS_AWS_CE_COMMITMENT_PAYMENT_OPTIONS` at startup. Reuse the comma-list
  parser, deduplicate entries, and fail startup for invalid values.
- Apply each combination through the existing source runner and AWS client. Each
  combination participates independently in failure isolation. The request still
  shares credentials, the attempt budget, and cancellation across sources.
- Use AWS's response term and payment when present. Fill omitted values from the
  request and qualify IDs for non-default pairs using the existing ID hash.
  Use the requested pair in alternate offer identities so optional response
  fields cannot change the ID.
  Keep existing IDs for the default pair so stored exclusions still match.
- Keep the existing SDK page summary. It sums the rows on a page, which can
  include alternative offers on the same usage.

## Risks and Trade-offs

Additional combinations consume extra AWS requests. Default settings produce
the same calls. Document the multiplier and the interpretation of page totals.
