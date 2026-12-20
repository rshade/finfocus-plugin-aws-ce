## Context

AWS retains resource data from midnight UTC fourteen days ago.

## Goals / Non-Goals

Keep the bill and show which earlier days are estimates. Leave gaps inside retention alone.

## Decisions

Cache only the AWS interval. Compute one rate across all rows per distinct completed date, including zero charges and root volumes. Decline when no complete date exists.

## Risks / Trade-offs

Stopped days before retention may be overstated. Explicit estimated provenance identifies them.
