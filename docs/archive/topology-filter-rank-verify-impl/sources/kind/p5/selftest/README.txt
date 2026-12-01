selftest/ — dry test of the scripts of kind/p5 without a cluster (see the header of selftest.sh).

  selftest.sh      the test; `SELFTEST_CHANGES=0 selftest/selftest.sh` for the quick part
  final-tip.sh     rewrites a copy of the results as the final tip of P5 is expected to report them (the tiers of
                   "Search:" widest first; no "Search:" next to Pipelined tasks): expectations, not observations
  fabricate-launcher.sh  adds records of the scenario launcher (added to run.sh after the model was recorded) to a copy
                   of the results: expectations, not observations
  expect-final.env the expectations of compare.sh for that copy
  expect-8f3f6bd99.env  the expectations for the tip between the two passes of the code review
  expect-9b972fccd.env  the expectations of compare.sh for the commit of the model
  model/           results of the rehearsal, a complete run of verify.sh on 9b972fccd and e39182339 (NOT evidence): the
                   records compare.sh is tried on
  compare-model.example.txt  what compare.sh prints for the model with the fabricated launcher records
  last-run.txt     output of the last complete run of selftest.sh
