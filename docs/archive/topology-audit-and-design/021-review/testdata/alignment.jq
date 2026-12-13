(map(select(.arm=="all"))|INDEX(.seed|tostring)) as $historical |
map(select(.Seed!=null and .Seed<=1200)) | sort_by(.Seed) |
{historical: ($historical | length), sampled:length,
 differentMinTier:[.[]|select(.MinTier!=$historical[.Seed|tostring].minimumTier)|.Seed],
 differentPlacement:[.[]|select((.Normal//{})!=($historical[.Seed|tostring].placement//{}))|.Seed],
 differentTier:[.[]|select(.NormalTier!=($historical[.Seed|tostring].actualTier//0))|.Seed]}
