"""Second review: a variant of the prototype's scope_repair.go for `go test -overlay`.
With IR8_CROSS=1 a promoted SubJob that is blocked again may also move in front of promoted
SubJobs with a narrower tier limit (it then sorts with the narrowest limit of the promoted set;
inside one limit the order stays "blocked last first") when a promoted SubJob ahead of it
differs from it. Without the variable the file behaves like the original.
The worktree is not written: the variant lives in this directory.

  uv run --no-project python make_variant.py /tmp/vc-r8-up2
"""
import json, os, sys

wt = sys.argv[1]
src_path = os.path.join(wt, "pkg/scheduler/actions/allocate/scope_repair.go")
src = open(src_path, encoding="utf-8").read()

def rep(old, new, count=1):
    global src
    assert src.count(old) == count, (old, src.count(old))
    src = src.replace(old, new)

rep('import (\n\t"encoding/json"\n', 'import (\n\t"encoding/json"\n\t"os"\n')
# worthMoving: any promoted SubJob ahead that differs, whatever its tier limit
rep('\t\t\tif l.key[ahead][0] == l.key[id][0] && l.shape[ahead] != l.shape[id] {\n\t\t\t\treturn true\n\t\t\t}',
    '\t\t\tif (ir8Cross() || l.key[ahead][0] == l.key[id][0]) && l.shape[ahead] != l.shape[id] {\n\t\t\t\treturn true\n\t\t\t}')
# promote: remember which blocked SubJobs were promoted before
rep('func (l *repairLadder) promote(blocked []api.SubJobID, move bool) []api.SubJobID {\n\tbefore := l.promoted.Len()\n',
    'func (l *repairLadder) promote(blocked []api.SubJobID, move bool) []api.SubJobID {\n\tbefore := l.promoted.Len()\n'
    '\twasPromoted := sets.New[api.SubJobID]()\n\tfor _, id := range blocked {\n\t\tif l.promoted.Has(id) {\n\t\t\twasPromoted.Insert(id)\n\t\t}\n\t}\n')
rep('\tl.batch++\n\tmet := 0\n\tfor _, id := range blocked {\n\t\tif l.promoted.Has(id) {\n\t\t\tl.stamp[id] = [2]int{l.batch, met}\n\t\t\tmet++\n\t\t}\n\t}\n',
    '\tl.batch++\n\tmet := 0\n\tfor _, id := range blocked {\n\t\tif l.promoted.Has(id) {\n\t\t\tl.stamp[id] = [2]int{l.batch, met}\n\t\t\tmet++\n'
    '\t\t\tif ir8Cross() && move && wasPromoted.Has(id) {\n\t\t\t\tif ir8Lifted[l] == nil {\n\t\t\t\t\tir8Lifted[l] = map[api.SubJobID]int{}\n\t\t\t\t}\n\t\t\t\tir8Lifted[l][id] = l.batch\n\t\t\t\tir8CrossMoves++\n\t\t\t}\n'
    '\t\t}\n\t}\n')
rep('\t\tcase "limit-recent":\n\t\t\tif l.key[first[i]][0] != l.key[first[j]][0] {\n\t\t\t\treturn l.key[first[i]][0] < l.key[first[j]][0]\n\t\t\t}',
    '\t\tcase "limit-recent":\n\t\t\tif li, lj := ir8Limit(l, first[i]), ir8Limit(l, first[j]); li != lj {\n\t\t\t\treturn li < lj\n\t\t\t}')
src += '''
// ---- independent review, second pass: variant switch (overlay only) ----

func ir8Cross() bool { return os.Getenv("IR8_CROSS") == "1" }

// ir8Lifted: per ladder, the promoted SubJobs that were blocked again and moved
// to the very front, with the promotion in which they moved.
var ir8Lifted = map[*repairLadder]map[api.SubJobID]int{}

// ir8CrossMoves counts such moves.
var ir8CrossMoves int

// ir8Limit: the tier limit a promoted SubJob sorts with. A SubJob that moved
// sorts with the narrowest limit of the promoted set; inside one limit the
// order stays the design's (blocked last first).
func ir8Limit(l *repairLadder, id api.SubJobID) float64 {
	if _, moved := ir8Lifted[l][id]; !moved {
		return l.key[id][0]
	}
	low := l.key[id][0]
	for other := range l.promoted {
		if l.key[other][0] < low {
			low = l.key[other][0]
		}
	}
	return low
}
'''
here = os.path.dirname(os.path.abspath(__file__))
out = os.path.join(here, "scope_repair_ir8_cross.go.txt")
open(out, "w", encoding="utf-8").write(src)
json.dump({"Replace": {src_path: out}}, open(os.path.join(here, "overlay.json"), "w"), indent=1)
print("written", out)
