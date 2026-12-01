| run | argument set | runs x 20 sessions | PodGroup updates off / on | of them in sessions that see an unchanged cluster off / on | pod updates off / on | PodGroup events off / on | pod events off / on | summary-only PodGroup updates (on) | of them in an unchanged cluster | sessions that differ beyond the summary |
|---|---|---|---|---|---|---|---|---|---|---|
| pods run | `rank` | 240 | 905 / 931 | 217 / 236 | 4771 / 4938 | 3797 / 3795 | 4771 / 4938 | 3 | 0 | ties at random |
| pods run | `tie+rank` | 240 | 919 / 923 | 232 / 232 | 4785 / 4785 | 3794 / 3794 | 4785 / 4785 | 4 | 0 | 4 of 4800 |
| pods run | `rank+fit` | 240 | 916 / 899 | 226 / 211 | 4784 / 4652 | 3780 / 3811 | 4784 / 4652 | 3 | 0 | ties at random |
| pods run | `tie+rank+fit` | 240 | 919 / 923 | 233 / 233 | 4696 / 4696 | 3794 / 3794 | 4696 / 4696 | 4 | 0 | 4 of 4800 |
| pods run | `tie+rank+sg` | 300 | 1116 / 1120 | 274 / 274 | 6194 / 6194 | 4891 / 4891 | 6194 / 6194 | 4 | 0 | 4 of 6000 |
| pods run | `rank+fit+sg` | 300 | 1116 / 1134 | 281 / 293 | 6254 / 6258 | 4886 / 4903 | 6254 / 6258 | 4 | 0 | ties at random |
| pods run | `tie+rank+fit+sg` | 240 | 909 / 913 | 222 / 222 | 4486 / 4486 | 3757 / 3757 | 4486 / 4486 | 4 | 0 | 4 of 4800 |
| pods run | `rank+fit+sg+queue` | 300 | 1119 / 1145 | 278 / 299 | 6231 / 6223 | 4927 / 4910 | 6231 / 6223 | 5 | 0 | ties at random |
| pods run | `tie+rank+fit+sg+queue` | 240 | 914 / 918 | 226 / 226 | 4602 / 4602 | 3776 / 3776 | 4602 / 4602 | 4 | 0 | 4 of 4800 |
| pods run | `rank+retry` | 300 | 1126 / 1106 | 281 / 263 | 6408 / 6317 | 4884 / 4893 | 6408 / 6317 | 4 | 0 | ties at random |
| pods run | `tie+rank+retry` | 300 | 1107 / 1111 | 267 / 267 | 6217 / 6217 | 4874 / 4874 | 6217 / 6217 | 4 | 0 | 4 of 6000 |
| pods run | `rank+fit+retry` | 300 | 1088 / 1114 | 250 / 274 | 6094 / 6232 | 4893 / 4908 | 6094 / 6232 | 4 | 0 | ties at random |
| pods run | `tie+rank+fit+retry` | 300 | 1107 / 1111 | 268 / 268 | 6100 / 6100 | 4874 / 4874 | 6100 / 6100 | 4 | 0 | 4 of 6000 |
| pods run | `tie+rank+sg+retry` | 300 | 1100 / 1104 | 256 / 256 | 5977 / 5977 | 4820 / 4820 | 5977 / 5977 | 4 | 0 | 4 of 6000 |
| pods run | `rank+fit+sg+queue+retry` | 240 | 894 / 914 | 204 / 221 | 4407 / 4452 | 3722 / 3724 | 4407 / 4452 | 3 | 0 | ties at random |
| pods run | `tie+rank+fit+sg+queue+retry` | 240 | 907 / 911 | 217 / 217 | 4408 / 4408 | 3723 / 3723 | 4408 / 4408 | 4 | 0 | 4 of 4800 |
| pods run | `rank+region` | 60 | 206 / 222 | 56 / 72 | 1748 / 1795 | 1149 / 1150 | 1748 / 1795 | 0 | 0 | ties at random |
| pods run | `tie+rank+region` | 60 | 210 / 210 | 61 / 61 | 1762 / 1762 | 1151 / 1151 | 1762 / 1762 | 0 | 0 | 0 of 1200 |
| pods run | `rank+fit+region` | 60 | 223 / 222 | 73 / 73 | 1854 / 1761 | 1152 / 1148 | 1854 / 1761 | 0 | 0 | ties at random |
| pods run | `tie+rank+fit+region` | 60 | 210 / 210 | 61 / 61 | 1760 / 1760 | 1151 / 1151 | 1760 / 1760 | 0 | 0 | 0 of 1200 |
| pods run | `tie+rank+fit+sg+region` | 60 | 214 / 214 | 61 / 61 | 1758 / 1758 | 1134 / 1134 | 1758 / 1758 | 0 | 0 | 0 of 1200 |
| pods run | `tie+rank+fit+sg+queue+region` | 60 | 214 / 214 | 61 / 61 | 1758 / 1758 | 1134 / 1134 | 1758 / 1758 | 0 | 0 | 0 of 1200 |
| pods run | `rank+fit+sg+queue+retry+region` | 60 | 199 / 218 | 50 / 69 | 1727 / 1752 | 1112 / 1130 | 1727 / 1752 | 0 | 0 | ties at random |
| pods run | `tie+rank+fit+sg+queue+retry+region` | 60 | 205 / 205 | 52 / 52 | 1711 / 1711 | 1116 / 1116 | 1711 / 1711 | 0 | 0 | 0 of 1200 |
| pods run, job cache | `rank` | 240 | 864 / 866 | 150 / 151 | 3898 / 3840 | 3795 / 3795 | 3898 / 3840 | 0 | 0 | ties at random |
| pods run, job cache | `tie+rank` | 240 | 849 / 850 | 136 / 136 | 3767 / 3767 | 3794 / 3794 | 3767 / 3767 | 1 | 0 | 1 of 4800 |
| pods run, job cache | `rank+fit` | 240 | 854 / 847 | 140 / 131 | 3733 / 3523 | 3799 / 3794 | 3733 / 3523 | 1 | 0 | ties at random |
| pods run, job cache | `tie+rank+fit` | 240 | 847 / 848 | 134 / 134 | 3549 / 3549 | 3794 / 3794 | 3549 / 3549 | 1 | 0 | 1 of 4800 |
| pods run, job cache | `tie+rank+sg` | 300 | 1037 / 1038 | 163 / 163 | 4855 / 4855 | 4891 / 4891 | 4855 / 4855 | 1 | 0 | 1 of 6000 |
| pods run, job cache | `rank+fit+sg` | 300 | 1026 / 1040 | 154 / 166 | 4642 / 4892 | 4911 / 4913 | 4642 / 4892 | 1 | 0 | ties at random |
| pods run, job cache | `tie+rank+fit+sg` | 240 | 848 / 849 | 134 / 134 | 3510 / 3510 | 3757 / 3757 | 3510 / 3510 | 1 | 0 | 1 of 4800 |
| pods run, job cache | `rank+fit+sg+queue` | 300 | 999 / 1024 | 131 / 153 | 4704 / 4750 | 4923 / 4910 | 4704 / 4750 | 0 | 0 | ties at random |
| pods run, job cache | `tie+rank+fit+sg+queue` | 240 | 839 / 840 | 126 / 126 | 3466 / 3466 | 3776 / 3776 | 3466 / 3466 | 1 | 0 | 1 of 4800 |
| pods run, job cache | `rank+retry` | 300 | 1095 / 1085 | 228 / 220 | 5927 / 5715 | 4919 / 4893 | 5927 / 5715 | 2 | 0 | ties at random |
| pods run, job cache | `tie+rank+retry` | 300 | 1081 / 1084 | 220 / 220 | 5780 / 5780 | 4874 / 4874 | 5780 / 5780 | 3 | 0 | 3 of 6000 |
| pods run, job cache | `rank+fit+retry` | 300 | 1072 / 1050 | 205 / 187 | 5702 / 5393 | 4920 / 4877 | 5702 / 5393 | 3 | 0 | ties at random |
| pods run, job cache | `tie+rank+fit+retry` | 300 | 1080 / 1083 | 219 / 219 | 5519 / 5519 | 4874 / 4874 | 5519 / 5519 | 3 | 0 | 3 of 6000 |
| pods run, job cache | `tie+rank+sg+retry` | 300 | 1073 / 1076 | 209 / 209 | 5516 / 5516 | 4820 / 4820 | 5516 / 5516 | 3 | 0 | 3 of 6000 |
| pods run, job cache | `rank+fit+sg+queue+retry` | 240 | 899 / 883 | 192 / 176 | 4056 / 3997 | 3740 / 3740 | 4056 / 3997 | 2 | 0 | ties at random |
| pods run, job cache | `tie+rank+fit+sg+queue+retry` | 240 | 877 / 880 | 170 / 170 | 3932 / 3932 | 3723 / 3723 | 3932 / 3932 | 3 | 0 | 3 of 4800 |
| pods run, job cache | `rank+region` | 60 | 207 / 219 | 58 / 68 | 1683 / 1768 | 1151 / 1155 | 1683 / 1768 | 0 | 0 | ties at random |
| pods run, job cache | `tie+rank+region` | 60 | 207 / 207 | 57 / 57 | 1703 / 1703 | 1151 / 1151 | 1703 / 1703 | 0 | 0 | 0 of 1200 |
| pods run, job cache | `rank+fit+region` | 60 | 203 / 218 | 53 / 69 | 1719 / 1683 | 1152 / 1153 | 1719 / 1683 | 0 | 0 | ties at random |
| pods run, job cache | `tie+rank+fit+region` | 60 | 207 / 207 | 57 / 57 | 1702 / 1702 | 1151 / 1151 | 1702 / 1702 | 0 | 0 | 0 of 1200 |
| pods run, job cache | `tie+rank+fit+sg+region` | 60 | 211 / 211 | 57 / 57 | 1700 / 1700 | 1134 / 1134 | 1700 / 1700 | 0 | 0 | 0 of 1200 |
| pods run, job cache | `tie+rank+fit+sg+queue+region` | 60 | 211 / 211 | 57 / 57 | 1700 / 1700 | 1134 / 1134 | 1700 / 1700 | 0 | 0 | 0 of 1200 |
| pods run, job cache | `rank+fit+sg+queue+retry+region` | 60 | 212 / 223 | 62 / 74 | 1822 / 1780 | 1135 / 1129 | 1822 / 1780 | 0 | 0 | ties at random |
| pods run, job cache | `tie+rank+fit+sg+queue+retry+region` | 60 | 209 / 209 | 56 / 56 | 1719 / 1719 | 1116 / 1116 | 1719 / 1719 | 0 | 0 | 0 of 1200 |
