selftest/ — dry test of the scripts of kind/p9 without a cluster (see the header of selftest.sh).

  selftest.sh                         the test; `SELFTEST_CHANGES=0 selftest/selftest.sh` for the quick part
  fabricate.sh                        adds P9b records by hand to the results of a run without P9b (expectations,
                                      not observations); used by selftest.sh
  last-run.txt                        output of the last complete run of selftest.sh
  compare-fabricated.example.txt      what compare.sh prints for the fabricated results: an example of the P9b sections
  before-p9b/                         the scripts as they were for the run of 2026-11-30 08:46 UTC (results-p9 of
                                      P9a d942869d7 and P9c 079edaa8e), with SHA256SUMS; kept for reference, not to be run
  model/                              sim.py, show.py: a model of the retry rule (racks of one node, SubGroups of
                                      one pod) with which the layout of the scenario "skip" was found
  report-table.sh, report-facts.sh    print the table scenario x configuration and the numbers of the report from a
                                      results directory (read only): `selftest/report-table.sh results-p9`
  compare.sh.as-during-the-run-20261130T162940Z
                                      compare.sh as it was during the complete run of 2026-11-30 16:29 UTC (sha256
                                      b1984bcf...a2beb, as in results-p9/scripts-during-the-run.sha256); copied to kind/p9
                                      and run on results-p9 it writes results-p9/compare-as-run.txt again. Not to be used.
  fix-compare-after-the-run.pl        the one edit made after that run (compare.sh: k4 of base and base-key is
                                      compared by the first record of each; fabricate.sh and selftest.sh follow)
