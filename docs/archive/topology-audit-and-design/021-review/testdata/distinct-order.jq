def stats:
{sample:length, feasible:map(select(.MinTier>0))|length,
 failed:map(select(.NormalTier==0))|length,
 missed:map(select(.NormalTier==0 and .MinTier>0))|length,
 missedDescending:map(select(.DescendingTier==0 and .MinTier>0))|length,
 rescued:map(select(.NormalTier==0 and .DescendingTier>0))|map(.Seed),
 lost:map(select(.NormalTier>0 and .DescendingTier==0))|map(.Seed),
 stillMissed:map(select(.NormalTier==0 and .DescendingTier==0 and .MinTier>0))|map(.Seed),
 moved:map(select(.NormalTier>0 and .DescendingTier>0 and .Normal!=.Descending))|length,
 wider:map(select(.NormalTier>0 and .DescendingTier>.NormalTier))|length,
 narrower:map(select(.DescendingTier>0 and .NormalTier>.DescendingTier))|length};
map(select((.Sizes | unique | length)>1)) | sort_by(.Seed) | group_by(.Seed>1200) | map({set:(if .[0].Seed>1200 then "1201-6000" else "1-1200" end),all:stats, topology:map(select(.Routed))|stats, plain:map(select(.Routed|not))|stats})
