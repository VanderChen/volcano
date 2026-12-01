# Applied after the complete run of 2026-11-30 16:29 ended: compare.sh only (and the selftest that tries it).
undef $/;
sub edit {
    my ($file, @pairs) = @_;
    open(my $f, '<', $file) or die; my $s = <$f>; close($f);
    while (@pairs) {
        my ($what, $old, $new) = splice(@pairs, 0, 3);
        my $n = () = $s =~ /\Q$old\E/g; die "$file: edit '$what': $n matches\n" unless $n == 1;
        $s =~ s/\Q$old\E/$new/;
    }
    open($f, '>', $file) or die; print $f $s; close($f);
}
edit('compare.sh',
'k4 of base-key', <<'OLD', <<'NEW');
for label in base-key off p9c-off p9b-off; do
    for file in k4.txt k34.txt k37.txt k38.txt k36.txt k35.txt k23.txt pvc.txt region.txt; do
        same "${file%.txt}" base "${label}" "${file}"
    done
OLD
# k4 is run twice where the allocate arguments have the retry and once where
# they have not (run.sh), also where the scheduler ignores the argument
# (base-key). What both configurations have is compared: the first record of
# each.
first_record() { normal <(sed -n 1p "$1"); }
records() { grep -c . "$(dir "$1")/$2" 2>/dev/null || true; }
for label in base-key off p9c-off p9b-off; do
    same "k4 (the first record of each; base has $(records base k4.txt), ${label} has $(records "${label}" k4.txt))" base "${label}" k4.txt first_record
    for file in k34.txt k37.txt k38.txt k36.txt k35.txt k23.txt pvc.txt region.txt; do
        same "${file%.txt}" base "${label}" "${file}"
    done
NEW
edit('selftest/fabricate.sh',
'repetitions', <<'OLD', <<'NEW');
# --- the configurations of P9b, from those of P9c -------------------------------
OLD
# --- the repetitions of run.sh ------------------------------------------------------
# k4 and pvc run once where the allocate arguments have no retry (base, off, p9c-off) and twice elsewhere, also in
# base-key, whose scheduler ignores the argument; k5 runs once. The source has two runs of each everywhere.
for label in base off p9c-off; do
    for file in k4.txt pvc.txt pvc-claim.txt; do
        if [[ -s "${label}/${file}" ]]; then sed -i '2,$d' "${label}/${file}"; fi
    done
done
for label in base base-key off on on-all p9c-off p9c-on p9c-on-all; do
    if [[ -s "${label}/k5.txt" ]]; then sed -i '2,$d' "${label}/k5.txt"; fi
done

# --- the configurations of P9b, from those of P9c -------------------------------
NEW
edit('selftest/selftest.sh',
'change', q{    changed "K36 with kinds takes four retries" p9b-on/k36.txt},
          q{    changed "the unmodified scheduler with the argument places k4" base-key/k4.txt '1s/ running=0\/2 on=- / running=2\/2 on=x-0=n2,y-0=n1 /' "base-key differs from base: k4"
    changed "K36 with kinds takes four retries" p9b-on/k36.txt});
print "ok\n";
