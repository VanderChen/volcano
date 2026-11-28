/*
Copyright 2026 The Volcano Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package allocate

import (
	"math"

	"k8s.io/apimachinery/pkg/types"

	"volcano.sh/volcano/pkg/scheduler/api"
)

// tieRound counts the scheduling cycles in which the allocate action tried to
// place one job.
type tieRound struct {
	// podGroup is the PodGroup the cycles were counted for. A job that is
	// deleted and created again under the same name starts over.
	podGroup types.UID
	// session is the last scheduling cycle that was counted.
	session types.UID
	// round is the number of earlier cycles that tried to place the job.
	round uint32
}

// tieRounds holds the tie round of every job the allocate action tried to
// place. It outlives a Session: a job that stays unschedulable is tried in
// round 0, then in round 1 in the next cycle, and so on.
type tieRounds map[api.JobID]*tieRound

// begin notes that the job is tried in the given session. Further calls for the
// same job in the same session do not advance its round.
func (r tieRounds) begin(session types.UID, job *api.JobInfo) {
	current, found := r[job.UID]
	if !found || current.podGroup != job.PgUID {
		r[job.UID] = &tieRound{podGroup: job.PgUID, session: session}
		return
	}
	if current.session != session {
		current.session = session
		current.round++
	}
}

// of returns the round of a job, which is zero for a job that was never begun.
func (r tieRounds) of(job api.JobID) uint32 {
	if current, found := r[job]; found {
		return current.round
	}
	return 0
}

// prune forgets the jobs that are no longer known to the scheduler.
func (r tieRounds) prune(jobs map[api.JobID]*api.JobInfo) {
	for job := range r {
		if _, found := jobs[job]; !found {
			delete(r, job)
		}
	}
}

// tieOrder orders the equally scored candidates of one unit: the HyperNodes of
// a job or SubJob, or the nodes of a task. The candidate with the smallest key
// comes first.
//
// The key depends only on the unit, the round and the candidate's name, so the
// same input is decided the same way wherever and whenever it is evaluated. The
// unit is part of the key so that different units spread over tied candidates
// instead of all preferring the same one. The round is part of the key so that
// a unit whose first choice led nowhere tries the tied candidates in another
// order in the next cycle, as a random choice would eventually do.
type tieOrder struct {
	// unit is the FNV-1a state after hashing the unit and a separator.
	unit uint64
	// round is added to the hash of a candidate before the final mix.
	round uint64
}

const (
	fnvOffset64 = 14695981039346656037
	fnvPrime64  = 1099511628211
)

// fnv1a continues the 64-bit FNV-1a hash over the bytes of s.
func fnv1a(hash uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		hash ^= uint64(s[i])
		hash *= fnvPrime64
	}
	return hash
}

func newTieOrder(unit string, round uint32) tieOrder {
	return tieOrder{
		unit:  fnv1a(fnv1a(fnvOffset64, unit), "\x00"),
		round: uint64(round) * 0x9e3779b97f4a7c15,
	}
}

// key returns the tie key of a candidate.
func (o tieOrder) key(candidate string) uint64 {
	// Hashing the round along with the names would leave most pairs of
	// candidates in the same order in every round, and names that differ only
	// in their last characters get hashes that are close to each other. Finish
	// with a mix in which every input bit affects every output bit.
	return mix64(fnv1a(o.unit, candidate) + o.round)
}

// mix64 is the finalizer of the SplitMix64 generator.
func mix64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

// less reports whether candidate a comes before candidate b.
func (o tieOrder) less(a, b string) bool {
	keyA, keyB := o.key(a), o.key(b)
	if keyA != keyB {
		return keyA < keyB
	}
	return a < b
}

// selectBestByTieKey returns one of the candidates with the highest score, as
// util.SelectBestNodeAndScore and util.SelectBestHyperNodeAndScore do, but
// instead of a random one the candidate that comes first in the tie order.
// The result does not depend on the order of the candidates or of the map.
func selectBestByTieKey[T any](scores map[float64][]T, name func(T) string, order tieOrder) (best T, bestScore float64, found bool) {
	var candidates []T
	bestScore = math.Inf(-1)
	for score, scored := range scores {
		if score > bestScore {
			bestScore = score
			candidates = scored
		}
	}
	if len(candidates) == 0 {
		return best, 0, false
	}
	best = candidates[0]
	bestName := name(best)
	bestKey := order.key(bestName)
	for _, candidate := range candidates[1:] {
		candidateName := name(candidate)
		key := order.key(candidateName)
		if key < bestKey || (key == bestKey && candidateName < bestName) {
			best, bestName, bestKey = candidate, candidateName, key
		}
	}
	return best, bestScore, true
}
