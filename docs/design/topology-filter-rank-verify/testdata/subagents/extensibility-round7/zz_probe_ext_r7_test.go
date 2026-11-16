/*
Round-7 extensibility probes for issue 004 (test only, no product code).

Q1: a queue bound to the nodes of one rack through api.QueueNodeFilterFn.
H:  a new hard HyperNode rule through the gradient callbacks plus a new
    HyperNode score through HyperNodeOrderFn.
*/

package allocate

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	v1 "k8s.io/api/core/v1"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

type extMode struct {
	name               string
	rank, fit, unified bool
}

func extModes() []extMode {
	modes := []extMode{
		{name: "current"},
		{name: "ranked", rank: true},
		{name: "ranked+fit", rank: true, fit: true},
	}
	// The unified node view exists only with the round-7 tweak overlay.
	if os.Getenv("EXT_R7_TWEAK") == "1" {
		modes = append(modes,
			extMode{name: "ranked+unifiedView", rank: true, unified: true},
			extMode{name: "ranked+fit+unifiedView", rank: true, fit: true, unified: true})
	}
	return modes
}

func (m extMode) action(t *testing.T) *Action {
	if m.unified {
		t.Setenv("VC_PROBE_UNIFIED_NODE_VIEW", "1")
	} else {
		t.Setenv("VC_PROBE_UNIFIED_NODE_VIEW", "")
	}
	a := New()
	a.rankThenVerify, a.fitBound = m.rank, m.fit
	a.trace = &DecisionTrace{}
	return a
}

// ---- Q1: queue bound to HyperNodes via QueueNodeFilterFn -------------------

const queueDomainPluginName = "probe-queue-domain"

type queueDomainPlugin struct {
	allowed func(queue, node string) bool
}

func (p *queueDomainPlugin) Name() string { return queueDomainPluginName }

func (p *queueDomainPlugin) OnSessionOpen(ssn *framework.Session) {
	ssn.AddQueueNodeFilterFn(p.Name(), func(queue *api.QueueInfo, nodes []*api.NodeInfo) []*api.NodeInfo {
		kept := make([]*api.NodeInfo, 0, len(nodes))
		for _, node := range nodes {
			if p.allowed(queue.Name, node.Name) {
				kept = append(kept, node)
			}
		}
		return kept
	})
}

func (p *queueDomainPlugin) OnSessionClose(*framework.Session) {}

func verdictCounts(trace *DecisionTrace, scopePrefix string) map[Verdict]int {
	counts := map[Verdict]int{}
	if trace == nil {
		return counts
	}
	for _, rec := range trace.Records {
		if !strings.HasPrefix(rec.Scope, scopePrefix) {
			continue
		}
		for _, c := range rec.Candidates {
			counts[c.Verdict]++
		}
	}
	return counts
}

func TestExtR7QueueBoundDomain(t *testing.T) {
	const tasks, nodesPerRack = 4, 4
	enabled := true
	for _, variant := range []string{"rackOnly", "rack+1nodeElsewhere"} {
		t.Logf("variant=%s", variant)
		t.Logf("| racks | mode | placed rack | ok | taskAttempts | attempts beyond %d | predicate | allocate | deallocate | hyperNodeOrder calls | job-level candidates: selected/failedVerify/pruned/notEvaluated | subJob-level: selected/failedVerify/pruned |", tasks)
		t.Logf("|---|---|---|---|---|---|---|---|---|---|---|---|")
		for _, racks := range []int{4, 16, 32} {
			allowedRack := rackName(0, racks/2)
			for _, mode := range extModes() {
				topo := buildProbeTopo(1, racks, nodesPerRack, "8", "16Gi", nil)
				pg, pods := hardJob("job", tasks, "4", "4Gi", 1, nil)
				// Every other rack is partly used: higher binpack score than
				// the queue's rack, and still room for the whole Job.
				var fillerNodes []string
				for r := 0; r < racks; r++ {
					if rackName(0, r) == allowedRack {
						continue
					}
					for n := 0; n < nodesPerRack; n++ {
						fillerNodes = append(fillerNodes, nodeName(0, r, n))
					}
				}
				fpg, fpods := fillerPods(fillerNodes, "2", "2Gi")
				tc := &uthelper.TestCommonStruct{
					Name:      fmt.Sprintf("q1-%s-%d-%s", variant, racks, mode.name),
					PodGroups: []*schedulingv1.PodGroup{pg, fpg},
					Pods:      append(pods, fpods...),
					Queues:    probeQueue(),
				}
				topo.apply(tc)
				plugin := &queueDomainPlugin{allowed: func(queue, node string) bool {
					if queue != "q1" {
						return true
					}
					if rackOfNode(node) == allowedRack {
						return true
					}
					return variant == "rack+1nodeElsewhere" && strings.HasSuffix(node, "-n0")
				}}
				extra := map[string]framework.PluginBuilder{
					queueDomainPluginName: func(framework.Arguments) framework.Plugin { return plugin },
				}
				action := mode.action(t)
				res := runProbe(t, tc, probeTiers(conf.PluginOption{Name: queueDomainPluginName, EnabledQueueNodeFilter: &enabled}), extra, action, nil)

				usedRacks := res.racks("job-")
				ok := res.count("job-") == tasks && len(usedRacks) == 1 && usedRacks[0] == allowedRack
				if !ok {
					t.Errorf("racks=%d mode=%s variant=%s: placed %d tasks in %v, want %d in %s", racks, mode.name, variant, res.count("job-"), usedRacks, tasks, allowedRack)
				}
				c := res.counters
				jobV := verdictCounts(action.trace, "job ")
				subV := verdictCounts(action.trace, "subJob ")
				t.Logf("| %d | %s | %v | %v | %d | %d | %d | %d | %d | %d | %d/%d/%d/%d | %d/%d/%d |",
					racks, mode.name, usedRacks, ok, c.prePredicate.Load(), c.prePredicate.Load()-tasks, c.predicate.Load(), c.allocate.Load(), c.deallocate.Load(),
					len(c.hyperNodeOrderCohorts),
					jobV[VerdictSelected], jobV[VerdictFailedVerify], jobV[VerdictPruned], jobV[VerdictNotEvaluated],
					subV[VerdictSelected], subV[VerdictFailedVerify], subV[VerdictPruned])
				if racks == 4 {
					for _, rec := range action.trace.Records {
						t.Logf("    record[%s]: %s", mode.name, rec.String())
					}
					t.Logf("    jobFitErrors[%s]: %q", mode.name, res.jobFitErrors["c1/job"])
				}
			}
		}
	}
}

// ---- H: new hard HyperNode rule + new HyperNode score ----------------------

const (
	domainRulePluginName = "probe-domain-rule"
	poolAnnotation       = "probe.volcano.sh/hypernode-pool"
	poolModeAnnotation   = "probe.volcano.sh/hypernode-pool-mode" // "" = container, "region" = usable region
	poolLabel            = "probe.volcano.sh/pool"
	energyLabel          = "probe.volcano.sh/energy"
)

type domainRulePlugin struct{}

// domainRuleGradientCalls counts how often the framework asked the plugin.
var domainRuleGradientCalls atomic.Int64

func (p *domainRulePlugin) Name() string { return domainRulePluginName }

func (p *domainRulePlugin) OnSessionOpen(ssn *framework.Session) {
	rule := func(job *api.JobInfo, root *api.HyperNodeInfo) api.HyperNodeGradientResult {
		domainRuleGradientCalls.Add(1)
		if job == nil || job.PodGroup == nil || job.PodGroup.Annotations[poolAnnotation] == "" {
			return api.HyperNodeGradientResult{Unconstrained: true}
		}
		pool := job.PodGroup.Annotations[poolAnnotation]
		byTier := map[int][]*api.HyperNodeInfo{}
		seen := map[string]bool{}
		queue := []*api.HyperNodeInfo{root}
		for len(queue) > 0 {
			hn := queue[0]
			queue = queue[1:]
			if hn == nil || seen[hn.Name] {
				continue
			}
			seen[hn.Name] = true
			if hn.HyperNode != nil && hn.HyperNode.Labels[poolLabel] == pool {
				byTier[hn.Tier()] = append(byTier[hn.Tier()], hn)
			}
			for child := range hn.Children {
				queue = append(queue, ssn.HyperNodes[child])
			}
		}
		tiers := make([]int, 0, len(byTier))
		for tier := range byTier {
			tiers = append(tiers, tier)
		}
		sort.Ints(tiers)
		var gradients [][]*api.HyperNodeInfo
		for _, tier := range tiers {
			sort.Slice(byTier[tier], func(i, j int) bool { return byTier[tier][i].Name < byTier[tier][j].Name })
			gradients = append(gradients, byTier[tier])
		}
		return api.HyperNodeGradientResult{
			Gradients: gradients,
			Scope:     job.PodGroup.Annotations[poolModeAnnotation] == "region",
		}
	}
	ssn.AddHyperNodeGradientForJobFn(p.Name(), func(job *api.JobInfo, hn *api.HyperNodeInfo, _ api.SearchPurpose) api.HyperNodeGradientResult {
		return rule(job, hn)
	})
	ssn.AddHyperNodeGradientForSubJobFn(p.Name(), func(subJob *api.SubJobInfo, hn *api.HyperNodeInfo, _ api.SearchPurpose) api.HyperNodeGradientResult {
		return rule(ssn.Jobs[subJob.Job], hn)
	})
	ssn.AddHyperNodeOrderFn(p.Name(), func(_ *api.SubJobInfo, hyperNodes map[string][]*api.NodeInfo) (map[string]float64, error) {
		scores := make(map[string]float64, len(hyperNodes))
		for name := range hyperNodes {
			hn := ssn.HyperNodes[name]
			if hn == nil || hn.HyperNode == nil {
				continue
			}
			if v, err := strconv.ParseFloat(hn.HyperNode.Labels[energyLabel], 64); err == nil {
				scores[name] = v
			}
		}
		return scores, nil
	})
}

func (p *domainRulePlugin) OnSessionClose(*framework.Session) {}

func domainRuleOption() conf.PluginOption {
	enabled := true
	return conf.PluginOption{Name: domainRulePluginName, EnabledHyperNodeGradient: &enabled, EnabledHyperNodeOrder: &enabled}
}

func domainRuleBuilders() map[string]framework.PluginBuilder {
	return map[string]framework.PluginBuilder{
		domainRulePluginName: func(framework.Arguments) framework.Plugin { return &domainRulePlugin{} },
	}
}

func labelRack(topo *probeTopo, rack, pool, energy string) {
	hn := topo.hyperMap[rack].HyperNode
	if hn.Labels == nil {
		hn.Labels = map[string]string{}
	}
	if pool != "" {
		hn.Labels[poolLabel] = pool
	}
	if energy != "" {
		hn.Labels[energyLabel] = energy
	}
}

func logRecordsWithTerms(t *testing.T, mode string, trace *DecisionTrace) {
	for _, rec := range trace.Records {
		var b strings.Builder
		fmt.Fprintf(&b, "%s within %q layer %d:", rec.Scope, rec.Within, rec.Layer)
		for _, c := range rec.Candidates {
			names := make([]string, 0, len(c.Terms))
			for name := range c.Terms {
				names = append(names, name)
			}
			sort.Strings(names)
			var terms []string
			for _, name := range names {
				terms = append(terms, fmt.Sprintf("%s=%.1f", name, c.Terms[name]))
			}
			fmt.Fprintf(&b, " #%d %s score=%.1f{%s} %s", c.Rank, c.HyperNode, c.Score, strings.Join(terms, ","), c.Verdict)
			if c.Reason != "" {
				fmt.Fprintf(&b, "[%s]", c.Reason)
			}
			b.WriteString(";")
		}
		t.Logf("    record[%s]: %s", mode, b.String())
	}
}

// H-a: container form. The Job's domain must be a HyperNode labelled pool=gold;
// among the gold racks the new score decides.
func TestExtR7NewDomainRuleAndScore(t *testing.T) {
	t.Logf("| case | mode | placed racks | want | ok | taskAttempts | predicate | allocate | deallocate |")
	t.Logf("|---|---|---|---|---|---|---|---|---|")
	type hCase struct {
		name string
		pool string
		want []string // any of
	}
	for _, hc := range []hCase{
		{name: "selector=gold", pool: "gold", want: []string{"z0-r03"}},
		{name: "no selector", pool: "", want: []string{"z0-r00", "z0-r02", "z0-r05"}},
	} {
		for _, mode := range extModes() {
			topo := buildProbeTopo(1, 6, 2, "8", "16Gi", nil)
			for rack, labels := range map[string][2]string{
				"z0-r00": {"", "100"}, "z0-r01": {"gold", "10"}, "z0-r02": {"", "100"},
				"z0-r03": {"gold", "40"}, "z0-r04": {"gold", "20"}, "z0-r05": {"", "100"},
			} {
				labelRack(topo, rack, labels[0], labels[1])
			}
			pg, pods := hardJob("job", 2, "8", "16Gi", 1, nil)
			if hc.pool != "" {
				pg.Annotations = map[string]string{poolAnnotation: hc.pool}
			}
			tc := &uthelper.TestCommonStruct{Name: "h-" + hc.name + "-" + mode.name, PodGroups: []*schedulingv1.PodGroup{pg}, Pods: pods, Queues: probeQueue()}
			topo.apply(tc)
			action := mode.action(t)
			res := runProbe(t, tc, probeTiers(domainRuleOption()), domainRuleBuilders(), action, nil)
			used := res.racks("job-")
			ok := res.count("job-") == 2 && len(used) == 1
			if ok {
				ok = false
				for _, w := range hc.want {
					ok = ok || used[0] == w
				}
			}
			if !ok {
				t.Errorf("case=%s mode=%s: placed %d tasks in %v, want one of %v", hc.name, mode.name, res.count("job-"), used, hc.want)
			}
			c := res.counters
			t.Logf("| %s | %s | %v | %v | %v | %d | %d | %d | %d |", hc.name, mode.name, used, hc.want, ok,
				c.prePredicate.Load(), c.predicate.Load(), c.allocate.Load(), c.deallocate.Load())
			logRecordsWithTerms(t, mode.name, action.trace)
			t.Logf("    jobFitErrors[%s]: %q", mode.name, res.jobFitErrors["c1/job"])
		}
	}
}

// H-b: the same rule as a usable region (prototype Scope + VC_PROBE_SCOPE_UNION):
// a tier-2 Job may span gold racks of one zone but may not use other racks.
func TestExtR7NewDomainRuleAsRegion(t *testing.T) {
	old := framework.ProbeScopeUnion
	defer func() { framework.ProbeScopeUnion = old }()
	t.Logf("| form | scopeUnion | mode | placed | racks | want | ok | taskAttempts | predicate | allocate | deallocate |")
	t.Logf("|---|---|---|---|---|---|---|---|---|---|---|")
	for _, form := range []struct {
		name       string
		region     bool
		scopeUnion bool
		wantPlaced int
	}{
		{name: "container", region: false, scopeUnion: false, wantPlaced: 0},
		{name: "region", region: true, scopeUnion: true, wantPlaced: 4},
		{name: "region(main semantics: Scope ignored)", region: true, scopeUnion: false, wantPlaced: 0},
	} {
		for _, mode := range extModes() {
			framework.ProbeScopeUnion = form.scopeUnion
			topo := buildProbeTopo(1, 4, 2, "8", "16Gi", nil)
			labelRack(topo, "z0-r01", "gold", "")
			labelRack(topo, "z0-r03", "gold", "")
			pg, pods := hardJob("job", 4, "8", "16Gi", 2, nil)
			pg.Annotations = map[string]string{poolAnnotation: "gold"}
			if form.region {
				pg.Annotations[poolModeAnnotation] = "region"
			}
			tc := &uthelper.TestCommonStruct{Name: "hb-" + form.name + "-" + mode.name, PodGroups: []*schedulingv1.PodGroup{pg}, Pods: pods, Queues: probeQueue()}
			topo.apply(tc)
			action := mode.action(t)
			res := runProbe(t, tc, probeTiers(domainRuleOption()), domainRuleBuilders(), action, nil)
			used := res.racks("job-")
			ok := res.count("job-") == form.wantPlaced
			for _, rack := range used {
				ok = ok && (rack == "z0-r01" || rack == "z0-r03")
			}
			if !ok {
				t.Errorf("form=%s mode=%s: placed %d tasks in %v, want %d in gold racks only", form.name, mode.name, res.count("job-"), used, form.wantPlaced)
			}
			c := res.counters
			t.Logf("| %s | %v | %s | %d | %v | %d | %v | %d | %d | %d | %d |", form.name, form.scopeUnion, mode.name, res.count("job-"), used, form.wantPlaced, ok,
				c.prePredicate.Load(), c.predicate.Load(), c.allocate.Load(), c.deallocate.Load())
			logRecordsWithTerms(t, mode.name, action.trace)
			for _, scope := range action.trace.Scopes {
				t.Logf("    scope[%s]: %+v", mode.name, scope)
			}
			t.Logf("    jobFitErrors[%s]: %q", mode.name, res.jobFitErrors["c1/job"])
		}
	}
}

// ---- Q3: quota per (queue, HyperNode) --------------------------------------
//
// AllocatableFn has no node or domain argument, so on main such a quota can
// only be a predicate that counts through the Allocate/Deallocate events
// (the nodegroup plugin's per-group resource limit works the same way).

const queueDomainQuotaPluginName = "probe-queue-domain-quota"

type queueDomainQuotaPlugin struct {
	// quota in milli-CPU per rack for queue q1
	quota func(rack string) float64
	used  map[string]float64
}

func (p *queueDomainQuotaPlugin) Name() string { return queueDomainQuotaPluginName }

func (p *queueDomainQuotaPlugin) OnSessionOpen(ssn *framework.Session) {
	p.used = map[string]float64{}
	for _, job := range ssn.Jobs {
		if job.Queue != "q1" {
			continue
		}
		for _, task := range job.Tasks {
			if task.NodeName != "" && task.Status != api.Pending {
				p.used[rackOfNode(task.NodeName)] += task.Resreq.MilliCPU
			}
		}
	}
	ssn.AddPredicateFn(p.Name(), func(task *api.TaskInfo, node *api.NodeInfo) error {
		job := ssn.Jobs[task.Job]
		if job == nil || job.Queue != "q1" {
			return nil
		}
		rack := rackOfNode(node.Name)
		if p.used[rack]+task.Resreq.MilliCPU > p.quota(rack) {
			return api.NewFitError(task, node, fmt.Sprintf("queue q1 quota in hyperNode %s exceeded (used %.0fm + %.0fm > %.0fm)",
				rack, p.used[rack], task.Resreq.MilliCPU, p.quota(rack)))
		}
		return nil
	})
	account := func(sign float64) func(*framework.Event) {
		return func(event *framework.Event) {
			if job := ssn.Jobs[event.Task.Job]; job != nil && job.Queue == "q1" {
				p.used[rackOfNode(event.Task.NodeName)] += sign * event.Task.Resreq.MilliCPU
			}
		}
	}
	ssn.AddEventHandler(&framework.EventHandler{AllocateFunc: account(1), DeallocateFunc: account(-1)})
}

func (p *queueDomainQuotaPlugin) OnSessionClose(*framework.Session) {}

// remaining is what a necessary-condition provider would report.
func (p *queueDomainQuotaPlugin) remaining(rack string) float64 { return p.quota(rack) - p.used[rack] }

type quotaScenario struct {
	tc          *uthelper.TestCommonStruct
	plugin      *queueDomainQuotaPlugin
	tiers       []conf.Tier
	extra       map[string]framework.PluginBuilder
	allowedRack string
}

// Every rack but one has 8 CPU of q1's quota left (the Job needs 16); the
// rack with enough quota is empty and therefore has the lowest binpack score.
func buildQuotaScenario(name string, racks int) *quotaScenario {
	const tasks, nodesPerRack = 4, 4
	enabled := true
	allowedRack := rackName(0, racks/2)
	topo := buildProbeTopo(1, racks, nodesPerRack, "8", "16Gi", nil)
	pg, pods := hardJob("job", tasks, "4", "4Gi", 1, nil)
	var fillerNodes []string
	for r := 0; r < racks; r++ {
		if rackName(0, r) == allowedRack {
			continue
		}
		for n := 0; n < nodesPerRack; n++ {
			fillerNodes = append(fillerNodes, nodeName(0, r, n))
		}
	}
	fpg, fpods := fillerPods(fillerNodes, "2", "2Gi") // 8 CPU of q1 per rack
	tc := &uthelper.TestCommonStruct{Name: name, PodGroups: []*schedulingv1.PodGroup{pg, fpg}, Pods: append(pods, fpods...), Queues: probeQueue()}
	topo.apply(tc)
	plugin := &queueDomainQuotaPlugin{quota: func(rack string) float64 {
		if rack == allowedRack {
			return 32000
		}
		return 16000
	}}
	return &quotaScenario{
		tc:          tc,
		plugin:      plugin,
		tiers:       probeTiers(conf.PluginOption{Name: queueDomainQuotaPluginName, EnabledPredicate: &enabled}),
		extra:       map[string]framework.PluginBuilder{queueDomainQuotaPluginName: func(framework.Arguments) framework.Plugin { return plugin }},
		allowedRack: allowedRack,
	}
}

func logQuotaRow(t *testing.T, racks int, mode string, sc *quotaScenario, action *Action, res *probeResult) {
	const tasks = 4
	usedRacks := res.racks("job-")
	ok := res.count("job-") == tasks && len(usedRacks) == 1 && usedRacks[0] == sc.allowedRack
	if !ok {
		t.Errorf("racks=%d mode=%s: placed %d tasks in %v, want %d in %s", racks, mode, res.count("job-"), usedRacks, tasks, sc.allowedRack)
	}
	c := res.counters
	jobV := verdictCounts(action.trace, "job ")
	subV := verdictCounts(action.trace, "subJob ")
	t.Logf("| %d | %s | %v | %v | %d | %d | %d | %d | %d | %d/%d/%d/%d | %d/%d/%d |",
		racks, mode, usedRacks, ok, c.prePredicate.Load(), c.prePredicate.Load()-tasks, c.predicate.Load(), c.allocate.Load(), c.deallocate.Load(),
		jobV[VerdictSelected], jobV[VerdictFailedVerify], jobV[VerdictPruned], jobV[VerdictNotEvaluated],
		subV[VerdictSelected], subV[VerdictFailedVerify], subV[VerdictPruned])
	if racks == 4 {
		for _, rec := range action.trace.Records {
			if strings.HasPrefix(rec.Scope, "job ") {
				t.Logf("    record[%s]: %s", mode, rec.String())
			}
		}
	}
}

const quotaHeader = "| racks | mode | placed rack | ok | taskAttempts | attempts beyond 4 | predicate | allocate | deallocate | job-level: selected/failedVerify/pruned/notEvaluated | subJob-level: selected/failedVerify/pruned |"

func TestExtR7QueueDomainQuotaVerifyOnly(t *testing.T) {
	t.Log(quotaHeader)
	t.Log("|---|---|---|---|---|---|---|---|---|---|---|")
	for _, racks := range []int{4, 16, 32} {
		for _, mode := range extModes() {
			sc := buildQuotaScenario(fmt.Sprintf("q3-%d-%s", racks, mode.name), racks)
			action := mode.action(t)
			res := runProbe(t, sc.tc, sc.tiers, sc.extra, action, nil)
			logQuotaRow(t, racks, mode.name, sc, action, res)
		}
	}
}

// H-c: the same rule on a Job that has no network topology, no SubGroup policy
// and no PodGroup anti-affinity. JobInfo.RequiresHyperNodeAllocate decides
// which Jobs enter the domain search; plugins are not asked.
func TestExtR7DomainRuleOnPlainJob(t *testing.T) {
	t.Logf("| job | mode | gradient callbacks invoked | placed | racks used | all in gold racks |")
	t.Logf("|---|---|---|---|---|---|")
	for _, hard := range []bool{false, true} {
		for _, mode := range extModes() {
			topo := buildProbeTopo(1, 6, 2, "8", "16Gi", nil)
			for _, rack := range []string{"z0-r01", "z0-r03", "z0-r04"} {
				labelRack(topo, rack, "gold", "")
			}
			var pg *schedulingv1.PodGroup
			var pods []*v1.Pod
			kind := "plain (no networkTopology)"
			if hard {
				kind = "hard tier 2"
				pg, pods = hardJob("job", 4, "8", "16Gi", 2, nil)
			} else {
				pg = util.BuildPodGroup("job", "c1", "q1", 4, nil, schedulingv1.PodGroupInqueue)
				for i := 0; i < 4; i++ {
					pods = append(pods, util.BuildPod("c1", fmt.Sprintf("job-p%02d", i), "", v1.PodPending, api.BuildResourceList("8", "16Gi"), "job",
						map[string]string{"volcano.sh/task-spec": "worker"}, nil))
				}
			}
			pg.Annotations = map[string]string{poolAnnotation: "gold", poolModeAnnotation: "region"}
			tc := &uthelper.TestCommonStruct{Name: "hc-" + mode.name, PodGroups: []*schedulingv1.PodGroup{pg}, Pods: pods, Queues: probeQueue()}
			topo.apply(tc)
			old := framework.ProbeScopeUnion
			framework.ProbeScopeUnion = true
			domainRuleGradientCalls.Store(0)
			res := runProbe(t, tc, probeTiers(domainRuleOption()), domainRuleBuilders(), mode.action(t), nil)
			framework.ProbeScopeUnion = old
			used := res.racks("job-")
			obeyed := true
			for _, rack := range used {
				obeyed = obeyed && (rack == "z0-r01" || rack == "z0-r03" || rack == "z0-r04")
			}
			t.Logf("| %s | %s | %d | %d | %v | %v |", kind, mode.name, domainRuleGradientCalls.Load(), res.count("job-"), used, obeyed)
			if hard && (!obeyed || res.count("job-") != 4) {
				t.Errorf("hard job mode=%s: placed %d in %v, want 4 in gold racks", mode.name, res.count("job-"), used)
			}
			if !hard && domainRuleGradientCalls.Load() != 0 {
				t.Errorf("plain job mode=%s: gradient callbacks were invoked %d times; the finding no longer holds", mode.name, domainRuleGradientCalls.Load())
			}
		}
	}
}
