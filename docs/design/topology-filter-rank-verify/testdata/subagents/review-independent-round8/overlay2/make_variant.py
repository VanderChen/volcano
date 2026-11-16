"""Third pass: a variant of the final prototype's scope_repair.go for `go test -overlay`.
IR8_NOLABELS=1: the labels of the pods are left out of what is compared (everything else as
in the design). IR8_NOSELECTOR=1: the node selector is left out. Without the variables the
file behaves like the original. The worktree is not written.

  uv run --no-project python make_variant.py /tmp/vc-r8-up2
"""
import json, os, sys

wt = sys.argv[1]
src_path = os.path.join(wt, "pkg/scheduler/actions/allocate/scope_repair.go")
src = open(src_path, encoding="utf-8").read()

def rep(old, new):
    global src
    assert src.count(old) == 1, (old, src.count(old))
    src = src.replace(old, new)

rep('import (\n\t"encoding/json"\n', 'import (\n\t"encoding/json"\n\t"os"\n')
rep('\tencoded, err := json.Marshal(struct {',
    '\tnodeSelector := spec.NodeSelector\n'
    '\tif os.Getenv("IR8_NOLABELS") == "1" {\n\t\tlabels = map[string]string{}\n\t}\n'
    '\tif os.Getenv("IR8_NOSELECTOR") == "1" {\n\t\tnodeSelector = nil\n\t}\n'
    '\tencoded, err := json.Marshal(struct {')
rep('task.Priority, spec.NodeSelector, nodeAffinity,', 'task.Priority, nodeSelector, nodeAffinity,')
here = os.path.dirname(os.path.abspath(__file__))
out = os.path.join(here, "scope_repair_ir8_fields.go.txt")
open(out, "w", encoding="utf-8").write(src)
json.dump({"Replace": {src_path: out}}, open(os.path.join(here, "overlay.json"), "w"), indent=1)
print("written", out)
