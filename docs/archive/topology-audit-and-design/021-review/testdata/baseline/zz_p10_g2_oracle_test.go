package allocate

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"testing"

	v1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	grouptopologyaffinity "volcano.sh/volcano/pkg/scheduler/plugins/group-topology-affinity"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// Keep these local so the same source compiles against upstream 2006640ed.
const (
	groupLabel = "topology.volcano.sh/group"
	groupValue = "llama-70b-prod"
)

func probeQueue() []*schedulingv1.Queue {
	return []*schedulingv1.Queue{util.BuildQueue("q1", 1, nil)}
}

type g2Config struct {
	name   string
	keys   []string
	region bool
}

type g2Result struct {
	Family       string            `json:"family"`
	Arm          string            `json:"arm"`
	Seed         int               `json:"seed"`
	MinimumTier  int               `json:"minimumTier"`
	JobTier      int               `json:"jobTier"`
	Placement    map[string]string `json:"placement"`
	ActualTier   int               `json:"actualTier"`
	MixedSizes   bool              `json:"mixedSizes"`
	AntiAffinity bool              `json:"antiAffinity"`
	Legal        bool              `json:"legal"`
}

func TestVC015G2Oracle(t *testing.T) {
	family := os.Getenv("VC015_G2_FAMILY")
	var generate func(int64) *singleJobScenario
	switch family {
	case "mixed":
		generate = genSingleJobScenario
	case "contention":
		generate = genContentionScenario
	default:
		t.Fatalf("unexpected VC015_G2_FAMILY %q", family)
	}
	start, count := g2EnvInt(t, "VC015_G2_START"), g2EnvInt(t, "VC015_G2_COUNT")
	if start < 1 || count < 1 || count > 100 {
		t.Fatalf("seed range must start at >=1 and contain 1–100 cases")
	}
	file, err := os.Create(os.Getenv("VC015_G2_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	out := json.NewEncoder(file)

	configs := []g2Config{{name: "off"}}
	if os.Getenv("VC015_G2_VARIANTS") == "1" {
		tie := []string{"deterministicTieBreakEnable"}
		ranked := []string{"deterministicTieBreakEnable", "hyperNodeRankVerifyEnable", "hyperNodeFitBoundEnable"}
		retry := append(append([]string{}, ranked...), "subJobOrderRetryEnable")
		all := append(append([]string{}, retry...), "subGroupJobRankVerifyEnable", "hyperNodeQueueNodeFilterEnable", "hyperNodeDecisionRecordEnable")
		configs = append(configs, g2Config{name: "tie", keys: tie},
			g2Config{name: "rank-fit", keys: ranked},
			g2Config{name: "rank-fit-region", keys: ranked, region: true},
			g2Config{name: "rank-fit-region-retry", keys: retry, region: true},
			g2Config{name: "all", keys: all, region: true})
	}

	for seed := start; seed < start+count; seed++ {
		reference := generate(int64(seed))
		mixed := family == "mixed" && mixSizes(reference, int64(seed))
		problem := extractOracleProblem(reference.tc)
		best := problem.minTier()
		anti := false
		for _, pg := range reference.tc.PodGroups {
			if pg.Name == "job" && pg.Spec.TopologyAffinity != nil {
				anti = pg.Spec.TopologyAffinity.PodGroupAntiAffinity != nil
			}
		}
		for _, cfg := range configs {
			scenario := generate(int64(seed))
			if family == "mixed" {
				mixSizes(scenario, int64(seed))
			}
			placement := g2Run(scenario, cfg)
			tier := 0
			if len(placement) > 0 {
				tier = placementTier(placement)
			}
			illegal := illegalPlacement(scenario.tc, placement)
			legal := illegal == "" && (len(placement) == 0 || (best > 0 && len(placement) == scenario.pods))
			if !legal {
				t.Errorf("seed=%d arm=%s placed=%d/%d oracle tier=%d legality=%q: %s",
					seed, cfg.name, len(placement), scenario.pods, best, illegal, scenario.summary)
			}
			result := g2Result{Family: family, Arm: cfg.name, Seed: seed, MinimumTier: best, JobTier: problem.jobTier,
				Placement: placement, ActualTier: tier, MixedSizes: mixed, AntiAffinity: anti, Legal: legal}
			if err := out.Encode(result); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func g2EnvInt(t *testing.T, variable string) int {
	t.Helper()
	value, err := strconv.Atoi(os.Getenv(variable))
	if err != nil {
		t.Fatalf("%s: %v", variable, err)
	}
	return value
}

func g2Run(scenario *singleJobScenario, cfg g2Config) map[string]string {
	tc := scenario.tc
	probeLabelLikeJobController(tc)
	tiers := probeTiers(conf.PluginOption{
		Name: grouptopologyaffinity.PluginName, EnabledHyperNodeGradient: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true),
		Arguments: map[string]interface{}{"antiaffinity.usable-region.enable": cfg.region},
	})
	// The task 004 observer does not declare the metadata it reads. Omitting
	// it lets the production same-kind optimization run without a test plugin
	// forcing every SubGroup into its own class.
	plugins := tiers[0].Plugins
	for i, plugin := range plugins {
		if plugin.Name == probePluginName {
			tiers[0].Plugins = append(plugins[:i], plugins[i+1:]...)
			break
		}
	}
	tc.Plugins = probePluginBuilders(&probeCounters{}, map[string]framework.PluginBuilder{
		grouptopologyaffinity.PluginName: grouptopologyaffinity.New,
	})
	delete(tc.Plugins, probePluginName)
	args := map[string]interface{}{}
	for _, key := range cfg.keys {
		args[key] = true
	}
	ssn := tc.RegisterSession(tiers, []conf.Configuration{{Name: "allocate", Arguments: args}})
	defer tc.Close()
	tc.Run([]framework.Action{New()})
	job := ssn.Jobs[api.JobID("c1/job")]
	if job == nil {
		panic(fmt.Sprintf("job missing from scenario %s", scenario.summary))
	}
	placement := map[string]string{}
	for _, task := range job.Tasks {
		if task.Pod.Status.Phase == v1.PodPending && task.Status != api.Pending && task.NodeName != "" {
			placement[task.Name] = task.NodeName
		}
	}
	return placement
}
