| Construction | Argument set | Task attempts off -> on | Trials of the retry | Candidates by end | Log lines at -v=3 off -> on | Jobs placed off / on |
|---|---|---|---|---|---|---|
| 1 job, 8 SubGroups of one kind, 2 zones | tie | 102 -> 102 (x 1.0) | 0 | capacity_short 14, promoted_subgroup_blocked_again 2 | 1162 -> 1162 (x 1.0) | 0 / 0 |
| 1 job, 8 SubGroups of one kind, 2 zones | all | 50 -> 50 (x 1.0) | 0 | capacity_short 14, promoted_subgroup_blocked_again 2 | 632 -> 632 (x 1.0) | 0 / 0 |
| 1 job, 8 SubGroups of one kind, 2 zones, a plugin that does not declare | tie | 102 -> 606 (x 5.9) | 14 | capacity_short 14, step_bound 2 | 1162 -> 5756 (x 5.0) | 0 / 0 |
| 1 job, 8 SubGroups of one kind, 2 zones, a plugin that does not declare | all | 50 -> 187 (x 3.7) | 14 | capacity_short 14, step_bound 2 | 632 -> 1896 (x 3.0) | 0 / 0 |
| 1 job, 8 SubGroups that are a kind each, 2 zones | tie | 102 -> 606 (x 5.9) | 14 | capacity_short 14, step_bound 2 | 1162 -> 5756 (x 5.0) | 0 / 0 |
| 1 job, 8 SubGroups that are a kind each, 2 zones | all | 50 -> 187 (x 3.7) | 14 | capacity_short 14, step_bound 2 | 632 -> 1896 (x 3.0) | 0 / 0 |
| 10 jobs, 8 SubGroups that are a kind each, 2 zones | tie | 1020 -> 6060 (x 5.9) | 140 | capacity_short 140, step_bound 20 | 11593 -> 57533 (x 5.0) | 0 / 0 |
| 10 jobs, 8 SubGroups that are a kind each, 2 zones | all | 500 -> 1906 (x 3.8) | 140 | capacity_short 140, step_bound 20 | 6293 -> 19077 (x 3.0) | 0 / 0 |
| 1 job, 16 SubGroups of one kind, 2 zones, a plugin that does not declare | tie | 334 -> 4414 (x 13.2) | 30 | capacity_short 30, step_bound 2 | 4018 -> 41100 (x 10.2) | 0 / 0 |
| 1 job, 16 SubGroups of one kind, 2 zones, a plugin that does not declare | all | 99 -> 664 (x 6.7) | 30 | capacity_short 30, step_bound 2 | 1788 -> 7260 (x 4.1) | 0 / 0 |
| 1 job, 16 SubGroups that are a kind each, 2 zones | tie | 334 -> 4414 (x 13.2) | 30 | capacity_short 30, step_bound 2 | 4018 -> 41100 (x 10.2) | 0 / 0 |
| 1 job, 16 SubGroups that are a kind each, 2 zones | all | 99 -> 664 (x 6.7) | 30 | capacity_short 30, step_bound 2 | 1788 -> 7260 (x 4.1) | 0 / 0 |
| 1 job, 16 SubGroups that are a kind each, 6 zones | tie | 1002 -> 13242 (x 13.2) | 90 | capacity_short 90, step_bound 6 | 12046 -> 123292 (x 10.2) | 0 / 0 |
| 1 job, 16 SubGroups that are a kind each, 6 zones | all | 298 -> 1940 (x 6.5) | 90 | capacity_short 90, step_bound 6 | 5360 -> 21564 (x 4.0) | 0 / 0 |
| 5 jobs, 16 SubGroups that are a kind each, 6 zones | tie | 5010 -> 66210 (x 13.2) | 450 | capacity_short 450, step_bound 30 | 60218 -> 616448 (x 10.2) | 0 / 0 |
| 5 jobs, 16 SubGroups that are a kind each, 6 zones | all | 1475 -> 9615 (x 6.5) | 450 | capacity_short 450, step_bound 30 | 26728 -> 107468 (x 4.0) | 0 / 0 |
| 1 job, 32 SubGroups that are a kind each, 2 zones | tie | 1182 -> 33918 (x 28.7) | 62 | capacity_short 62, step_bound 2 | 14722 -> 311084 (x 21.1) | 0 / 0 |
| 1 job, 32 SubGroups that are a kind each, 2 zones | all | 197 -> 2412 (x 12.2) | 62 | capacity_short 62, step_bound 2 | 5636 -> 28076 (x 5.0) | 0 / 0 |
