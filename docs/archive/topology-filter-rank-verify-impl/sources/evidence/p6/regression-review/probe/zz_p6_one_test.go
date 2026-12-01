package allocate

// Runs one case of the differential probe with the scheduler log, for looking
// into a difference: P6_CASE, P6_VARIANT, P6_V (klog verbosity, 4).

import (
	"flag"
	"os"
	"strconv"
	"testing"

	"k8s.io/klog/v2"
)

func TestP6One(t *testing.T) {
	if os.Getenv("P6_CASE") == "" {
		t.Skip("set P6_CASE")
	}
	index, _ := strconv.Atoi(os.Getenv("P6_CASE"))
	flags := flag.NewFlagSet("klog", flag.ContinueOnError)
	klog.InitFlags(flags)
	verbosity := os.Getenv("P6_V")
	if verbosity == "" {
		verbosity = "4"
	}
	_ = flags.Set("v", verbosity)
	_ = flags.Set("logtostderr", "true")
	defer func() { _ = flags.Set("v", "0") }()
	c := p6RandomCase(int64(index))
	t.Logf("scenario %s", c)
	for _, variant := range p6Variants() {
		if variant.name != os.Getenv("P6_VARIANT") {
			continue
		}
		for _, line := range p6Trace(c, variant) {
			t.Log(line)
		}
	}
}
