/*
Probe of issue 015, prototype only: attaches the prototype's in-memory DecisionTrace to the action
so that zz_beh015_texts_test.go can print what a decision record would contain. The prototype does
not output this record anywhere (no log, no metric, no condition message).
*/

package allocate

import "fmt"

func init() {
	beh015NewAction = func() (*Action, func() []string) {
		a := New()
		a.trace = &DecisionTrace{}
		return a, func() []string {
			var lines []string
			for _, record := range a.trace.Records {
				lines = append(lines, record.String())
			}
			for _, end := range a.trace.RepairEnds {
				lines = append(lines, fmt.Sprintf("retry ended: %+v", end))
			}
			return lines
		}
	}
}

func init() {
	beh015SetRound = func(round int) { tieRound = round }
}
