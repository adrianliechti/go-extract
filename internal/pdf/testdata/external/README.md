# External PDF regression data

The small CI fixtures and the full corpora are kept separately.

- The flat source directories are a small, committed CI suite. Their exact
  bytes are recorded in [`SHA256SUMS`](SHA256SUMS).
- `corpora/`, `sample-files/`, and `test_documents/` are complete pinned Git
  checkouts. They are ignored because the combined working trees are well over
  a gigabyte, but can be reproduced without choosing files by hand.

Run `task corpus-fixtures-verify` to check committed files. Use
`task corpus-layout-fetch` for project fixture repositories,
`task corpus-benchmark-fetch` for both benchmarks or `task corpus-fetch`
for all of them. Install Git LFS for repositories that track large files with
LFS. The xberg download also uses Python 3 and curl.

## Optional checks

- `task corpus-xberg` fetches the [cross-format test documents](https://github.com/xberg-io/test_documents/tree/e8bea3ab059b03314703d8c0440df3f793726e16)
  and verifies the payloads using the repository's pinned manifest. Allow
  about 730 MiB. Run `task test-corpus -- -v` to check the public dispatcher,
  format detection, UTF-8 output, intentional failure cases, Office and
  email fixtures. To reuse another checkout set `CORPUS=/absolute/path`
  on the task command line.
- `task corpus-synthetic-tables` fetches the 246 PDF and Markdown pairs.
  Run `go test ./internal/pdf -run TestSyntheticTableCorpus -count=1 -v`.
  Set `GO_EXTRACT_SYNTHETIC_TABLES` to the checkout root to reuse a local copy.
  The score compares cells on the 107 PDFs with text layers. It preserves
  column positions, normalizes whitespace and bold markers, ignores empty
  rows and counts each occurrence of a row only once per document. It reports
  extra rows separately. The other 139 PDFs require OCR.

The two optional Rust reference checks compare positioned text and full
Markdown separately. `ITEMS_STRICT=1` and `GOLDEN_STRICT=1` turn their
diagnostics into exact regression failures. Layout conventions can differ,
and a missing page object in `2013-app2.pdf` leaves a page number gap in
Go while the reference renumbers later pages.

## Committed CI cross-section

| Directory | Committed cases | What they exercise |
| --- | ---: | --- |
| `camelot/` | 3 PDFs | Nested tables, row spans, column spans, and partial rules |
| `markitdown/` | 6 PDF/Markdown pairs | Borderless and sparse tables, multipage invoices, ordinary prose, and an image-only scan |
| `pdfplumber/` | 3 PDFs | Non-zero page boxes, three-table ordering, and curved/path-based rules |
| `tabula/` | 3 PDF/CSV pairs | Multiple tables, spanning section rows, sparse financial records, and multilingual text |
| `pymupdf4llm/` | 5 PDF/Markdown pairs | Two-table layout, OCR routing, scientific multicolumn layout, and a hostile-link fixture |
| `synthetic-table-bench/` | 5 PDF/Markdown pairs | No borders, 50% and 90% sparse cells, mixed row/column merges, and three-level headers |
| `olmocr-bench/` | 1 PDF + 7 verified JSONL checks | Real-world table cell values and adjacency relationships used by Marker’s public benchmark |

Upstream Markdown and CSV files provide reference output. Projects differ
in heading syntax, inline styling and the use of HTML for spanning cells. The Go regressions assert the structural facts that should agree.

## Complete pinned sources

| Source | Revision | Local contents at this pin | Upstream license | Task |
| --- | --- | --- | --- | --- |
| [Camelot](https://github.com/camelot-dev/camelot/tree/7779eecfdab7a85ba12ec3d1285b305c7e327e3a/tests/files) | `7779eecfdab7a85ba12ec3d1285b305c7e327e3a` | Complete repository with 171 PDFs | MIT | `task corpus-camelot` |
| [MarkItDown](https://github.com/microsoft/markitdown/tree/9dc0d6579b8739c9d0671ff205e071e3053c7df1/packages/markitdown/tests/test_files) | `9dc0d6579b8739c9d0671ff205e071e3053c7df1` | Complete repository, fixtures, and expected outputs | MIT | `task corpus-markitdown` |
| [Tabula Java](https://github.com/tabulapdf/tabula-java/tree/2cdf3b4fd3f7e921dca8cc6814cdd9316be40f0f/src/test/resources/technology/tabula) | `2cdf3b4fd3f7e921dca8cc6814cdd9316be40f0f` | Complete repository with PDF, CSV, JSON, and TSV oracles | MIT | `task corpus-tabula` |
| [PyMuPDF4LLM](https://github.com/pymupdf/pymupdf4llm/tree/6e511542f672438215cbde2363199b864e772987/tests) | `6e511542f672438215cbde2363199b864e772987` | Complete repository and full `tests/` tree (10 PDFs, including every deterministic PDF/Markdown pair) | AGPL-3.0 | `task corpus-pymupdf4llm` |
| [pdfplumber](https://github.com/jsvine/pdfplumber/tree/4c64b92d5caccd71c645e98e0fabb0c4dba7ff45/tests) | `4c64b92d5caccd71c645e98e0fabb0c4dba7ff45` | Complete repository with 85 PDFs and assertion-based table oracles | MIT | `task corpus-pdfplumber` |
| [Marker](https://github.com/datalab-to/marker/tree/e1a6226adfaab4cd573cfa96e12d60905ee38036) | `e1a6226adfaab4cd573cfa96e12d60905ee38036` | Complete repository, tests, and benchmark adapters | Apache-2.0 | `task corpus-marker` |
| [olmOCR-Bench](https://huggingface.co/datasets/allenai/olmOCR-bench/tree/54a96a6fb6a2bd3b297e59869491db4d3625b711) | `54a96a6fb6a2bd3b297e59869491db4d3625b711` | 1,403 PDFs and 7,018 JSONL checks at this revision | ODC-BY-1.0 | `task corpus-olmocr` |
| [Synthetic Table Bench](https://huggingface.co/datasets/roma2025/synthetic-table-bench/tree/59455cf9f431df7e2812738ce2c359ecd90b8bca) | `59455cf9f431df7e2812738ce2c359ecd90b8bca` | 246 deterministic PDF/Markdown pairs at this revision | CC-BY-4.0 | `task corpus-synthetic-tables` |

Marker’s `tests/conftest.py` downloads `datalab-to/pdf_benchmark`, which is not
publicly accessible without credentials. The repository itself is included,
and its public benchmark path is covered by the complete olmOCR-Bench checkout.

The source repositories’ licenses describe their distributions. Individual
fixture documents can also retain third-party copyright or provenance. Keep
the pinned upstream source and its attribution when redistributing them.
