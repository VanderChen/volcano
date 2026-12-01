"""split.py <final decision_record.go> <final decision_record_test.go> <out dir>

Writes the two files as the commit "add the record of what a search decides
about HyperNodes" has them: the record without the three functions that read
the action (they come with the option, in the next commit), and of the tests
those of the types alone.
"""
import pathlib
import re
import sys

source, test, out = (pathlib.Path(p) for p in sys.argv[1:4])


def without_function(text, signature):
    """Removes the function that begins with the signature, with its comment."""
    start = text.index(signature)
    lines_before = text[:start].split("\n")
    # text[:start] ends with a newline: the last element is empty.
    assert lines_before[-1] == ""
    first = len(lines_before) - 1
    while first > 0 and lines_before[first - 1].startswith("//"):
        first -= 1
    head = "\n".join(lines_before[:first])
    end = text.index("\n}\n", start) + len("\n}\n")
    tail = text[end:]
    assert head.endswith("}\n") and tail.startswith("\n"), signature
    return head + tail


record = source.read_text()
for signature in (
    "func (alloc *Action) newDecisionRecords() *decisionRecords {",
    "func (alloc *Action) beginJobDecision(",
    "func (alloc *Action) finishJobDecision(job *api.JobInfo, placed bool) {",
):
    assert record.count(signature) == 1, signature
    record = without_function(record, signature)
for unused in ('\t"cmp"\n', '\t"slices"\n'):
    assert record.count(unused) == 1, unused
    record = record.replace(unused, "")
assert "alloc." not in record, "the record of this commit must not read the action"
(out / "decision_record.go").write_text(record)

tests = test.read_text()
header = tests[: tests.index("import (")]


def between(begin, end):
    return tests[tests.index(begin) : tests.index(end)]


body = between("// searchSummaryFormat is the form", "// searchSummaryOf returns") + between(
    "// rackCandidates returns", "// wantJobDecision is what"
)
imports = ['"fmt"', '"regexp"', '"slices"', '"strconv"', '"strings"', '"testing"', '"unicode/utf8"']
for name in imports:
    assert re.search(r"\b%s\." % name.strip('"').split("/")[-1], body), name
block = "import (\n" + "".join("\t%s\n" % name for name in imports)
block += '\n\t"github.com/stretchr/testify/assert"\n\n\t"volcano.sh/volcano/pkg/scheduler/api"\n)\n\n'
(out / "decision_record_test.go").write_text(header + block + body.rstrip("\n") + "\n")
