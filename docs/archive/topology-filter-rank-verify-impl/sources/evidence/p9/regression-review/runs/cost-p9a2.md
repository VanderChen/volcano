| Construction | Argument set | Task attempts off -> on | Trials of the retry | Candidates by end | Log lines at -v=3 off -> on | Jobs placed off / on |
|---|---|---|---|---|---|---|
| 1 job, 8 SubGroups of one kind, 2 zones | tie | 102 -> 704 (x 6.9) | 112 | step_bound 16 | 1162 -> 8710 (x 7.5) | 0 / 0 |
| 1 job, 8 SubGroups of one kind, 2 zones | all | 50 -> 285 (x 5.7) | 112 | step_bound 16 | 632 -> 4458 (x 7.1) | 0 / 0 |
| 1 job, 8 SubGroups of one kind, 2 zones, a plugin that does not declare | tie | 102 -> 704 (x 6.9) | 112 | step_bound 16 | 1162 -> 8710 (x 7.5) | 0 / 0 |
| 1 job, 8 SubGroups of one kind, 2 zones, a plugin that does not declare | all | 50 -> 285 (x 5.7) | 112 | step_bound 16 | 632 -> 4458 (x 7.1) | 0 / 0 |
| 1 job, 8 SubGroups that are a kind each, 2 zones | tie | 102 -> 704 (x 6.9) | 112 | step_bound 16 | 1162 -> 8710 (x 7.5) | 0 / 0 |
| 1 job, 8 SubGroups that are a kind each, 2 zones | all | 50 -> 285 (x 5.7) | 112 | step_bound 16 | 632 -> 4458 (x 7.1) | 0 / 0 |
| 10 jobs, 8 SubGroups that are a kind each, 2 zones | tie | 1020 -> 7040 (x 6.9) | 1120 | step_bound 160 | 11593 -> 87073 (x 7.5) | 0 / 0 |
| 10 jobs, 8 SubGroups that are a kind each, 2 zones | all | 500 -> 2886 (x 5.8) | 1120 | step_bound 160 | 6293 -> 44697 (x 7.1) | 0 / 0 |
| 1 job, 16 SubGroups of one kind, 2 zones, a plugin that does not declare | tie | 334 -> 4864 (x 14.6) | 480 | step_bound 32 | 4018 -> 61830 (x 15.4) | 0 / 0 |
| 1 job, 16 SubGroups of one kind, 2 zones, a plugin that does not declare | all | 99 -> 1114 (x 11.3) | 480 | step_bound 32 | 1788 -> 26190 (x 14.6) | 0 / 0 |
| 1 job, 16 SubGroups that are a kind each, 2 zones | tie | 334 -> 4864 (x 14.6) | 480 | step_bound 32 | 4018 -> 61830 (x 15.4) | 0 / 0 |
| 1 job, 16 SubGroups that are a kind each, 2 zones | all | 99 -> 1114 (x 11.3) | 480 | step_bound 32 | 1788 -> 26190 (x 14.6) | 0 / 0 |
| 1 job, 16 SubGroups that are a kind each, 6 zones | tie | 1002 -> 14592 (x 14.6) | 1440 | step_bound 96 | 12046 -> 185482 (x 15.4) | 0 / 0 |
| 1 job, 16 SubGroups that are a kind each, 6 zones | all | 298 -> 3290 (x 11.0) | 1440 | step_bound 96 | 5360 -> 78354 (x 14.6) | 0 / 0 |
| 5 jobs, 16 SubGroups that are a kind each, 6 zones | tie | 5010 -> 72960 (x 14.6) | 7200 | step_bound 480 | 60218 -> 927398 (x 15.4) | 0 / 0 |
| 5 jobs, 16 SubGroups that are a kind each, 6 zones | all | 1475 -> 16365 (x 11.1) | 7200 | step_bound 480 | 26728 -> 391418 (x 14.6) | 0 / 0 |
| 1 job, 32 SubGroups that are a kind each, 2 zones | tie | 1182 -> 35840 (x 30.3) | 1984 | step_bound 64 | 14722 -> 461062 (x 31.3) | 0 / 0 |
| 1 job, 32 SubGroups that are a kind each, 2 zones | all | 197 -> 4334 (x 22.0) | 1984 | step_bound 64 | 5636 -> 170366 (x 30.2) | 0 / 0 |
