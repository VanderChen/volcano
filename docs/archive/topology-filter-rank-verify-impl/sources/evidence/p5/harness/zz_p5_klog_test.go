package allocate

import (
	"flag"
	"io"
	"os"

	"k8s.io/klog/v2"
)

// Scratch only (E4 of the code review): sets the verbosity of klog for the
// whole test binary from P5_KLOG_V and discards what is logged, so that a
// benchmark measures the work of building the log lines.
func init() {
	verbosity := os.Getenv("P5_KLOG_V")
	if verbosity == "" {
		return
	}
	flags := flag.NewFlagSet("klog", flag.ContinueOnError)
	klog.InitFlags(flags)
	if err := flags.Set("v", verbosity); err != nil {
		panic(err)
	}
	klog.LogToStderr(false)
	klog.SetOutput(io.Discard)
}
