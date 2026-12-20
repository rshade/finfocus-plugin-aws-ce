## Why

Month-to-date views lose the resource bill once the start passes AWS retention (#149).

## What Changes

Query the retained portion and estimate earlier days from completed billed dates.

## Capabilities

### Modified Capabilities

- `actual-cost` changes resource lookback and result provenance.

## Impact

Resource responses can mix provenance. Totals queries and the wire schema stay unchanged.
