# Repair inputs

Damaged PDFs that once broke the repair path, kept as regression inputs (CC0).

- `type-through-reference.pdf`: 501 bytes, reduced by fuzzing. Its objects are damaged (a stream with a wrong length, an
  object whose `/Type` is an indirect reference) and it has no usable cross-reference table, so opening it runs the repair
  scan, which must not resolve references before the rebuilt table exists. `TestRepairScanReferenceInType` opens it.
