/*
Round-8 probes for issue 004: helpers shared by the probes of the retry that
ends by itself. Needs the round-8 prototype patch (DecisionTrace.RepairEnds)
and probes/prototype.
*/

package allocate

import (
	"fmt"
)

// The pods of every round-8 scenario carry the labels of the Job controller,
// among them an index that differs from pod to pod. A rule that compares all
// labels would put every SubJob in a class of its own.
func init() { probePodHook = probeLabelLikeJobController }

// designAction returns the allocate action with the retry of the design:
// the promoted set only grows and doubles per class; inside it narrower tier
// limit first, then the SubJobs blocked last; interchangeable orders are
// tried once; a promoted SubJob that is blocked again moves to the front of
// the promoted set when a promoted SubJob ahead of it is not interchangeable
// with it, otherwise the container ends; the counting condition is checked
// first.
func designAction(mutate func(*Action)) *Action {
	action := modeRankedFit.action()
	action.repairRule, action.repairKey = "double", "limit-recent"
	action.repairDedup, action.repairStop, action.repairPrecheck = true, true, "nodes"
	if mutate != nil {
		mutate(action)
	}
	return action
}

var endReasons = []string{endSucceeded, endPromotedBlocked, endFrontDoesNotFit, endNothingNew, endAsManyAsSubJobs, endCounting, endCapacity, endSameNodes}

// checkRepairEnds: every container the retry looked at ended exactly once,
// for one of the listed reasons, and the retries counted there are the
// retries that were started there.
func checkRepairEnds(trace *DecisionTrace) string {
	known := map[string]bool{}
	for _, reason := range endReasons {
		known[reason] = true
	}
	started, succeeded := map[string]int{}, map[string]bool{}
	for _, record := range trace.Repairs {
		key := record.Job + " in " + record.Container
		started[key]++
		succeeded[key] = succeeded[key] || record.Success
	}
	seen := map[string]bool{}
	for _, end := range trace.RepairEnds {
		key := end.Job + " in " + end.Container
		switch {
		case seen[key]:
			return key + ": ended twice"
		case !known[end.Reason]:
			return key + ": unknown reason " + end.Reason
		case end.Retries != started[key]:
			return fmt.Sprintf("%s: ended after %d retries, %d were started", key, end.Retries, started[key])
		case end.MaxSteps > 0 && end.Retries > end.MaxSteps:
			return fmt.Sprintf("%s: %d retries, the limit on the steps is %d", key, end.Retries, end.MaxSteps)
		case succeeded[key] != (end.Reason == endSucceeded):
			return key + ": the reason \"" + end.Reason + "\" does not match the outcome"
		}
		seen[key] = true
	}
	for key := range started {
		if !seen[key] {
			return key + ": retried but never ended"
		}
	}
	return ""
}
