| run | argument set | runs x 20 sessions | PodGroup updates off / on | of them in sessions that see an unchanged cluster off / on | pod updates off / on | PodGroup events off / on | pod events off / on | summary-only PodGroup updates (on) | of them in an unchanged cluster | sessions that differ beyond the summary |
|---|---|---|---|---|---|---|---|---|---|---|
| pods stay Binding | `rank` | 72 | 160 / 180 | 10 / 14 | 1531 / 1518 | 2421 / 2421 | 1531 / 1518 | 3 | 0 | ties at random |
| pods stay Binding | `tie+rank` | 72 | 155 / 157 | 2 / 2 | 1479 / 1479 | 2421 / 2421 | 1479 / 1479 | 2 | 0 | 2 of 1440 |
| pods stay Binding | `rank+fit` | 72 | 182 / 176 | 13 / 12 | 1548 / 1451 | 2421 / 2421 | 1548 / 1451 | 2 | 0 | ties at random |
| pods stay Binding | `tie+rank+fit` | 72 | 155 / 157 | 2 / 2 | 1417 / 1417 | 2421 / 2421 | 1417 / 1417 | 2 | 0 | 2 of 1440 |
| pods stay Binding | `tie+rank+fit+sg` | 72 | 154 / 156 | 2 / 2 | 1413 / 1413 | 2421 / 2421 | 1413 / 1413 | 2 | 0 | 2 of 1440 |
| pods stay Binding | `tie+rank+fit+sg+queue` | 72 | 154 / 156 | 2 / 2 | 1391 / 1391 | 2421 / 2421 | 1391 / 1391 | 2 | 0 | 2 of 1440 |
| pods stay Binding | `rank+fit+sg+queue+retry` | 72 | 174 / 156 | 5 / 10 | 1448 / 1409 | 2421 / 2421 | 1448 / 1409 | 2 | 0 | ties at random |
| pods stay Binding | `tie+rank+fit+sg+queue+retry` | 72 | 153 / 155 | 2 / 2 | 1385 / 1385 | 2421 / 2421 | 1385 / 1385 | 2 | 0 | 2 of 1440 |
| pods stay Binding | `rank+region` | 18 | 55 / 55 | 0 / 0 | 314 / 306 | 720 / 720 | 314 / 306 | 0 | 0 | ties at random |
| pods stay Binding | `tie+rank+region` | 18 | 53 / 53 | 0 / 0 | 321 / 321 | 720 / 720 | 321 / 321 | 0 | 0 | 0 of 360 |
| pods stay Binding | `rank+fit+region` | 18 | 58 / 49 | 0 / 0 | 312 / 275 | 720 / 720 | 312 / 275 | 0 | 0 | ties at random |
| pods stay Binding | `tie+rank+fit+region` | 18 | 53 / 53 | 0 / 0 | 321 / 321 | 720 / 720 | 321 / 321 | 0 | 0 | 0 of 360 |
| pods stay Binding | `tie+rank+fit+sg+region` | 18 | 53 / 53 | 0 / 0 | 321 / 321 | 720 / 720 | 321 / 321 | 0 | 0 | 0 of 360 |
| pods stay Binding | `tie+rank+fit+sg+queue+region` | 18 | 53 / 53 | 0 / 0 | 321 / 321 | 720 / 720 | 321 / 321 | 0 | 0 | 0 of 360 |
| pods stay Binding | `rank+fit+sg+queue+retry+region` | 18 | 50 / 55 | 0 / 0 | 301 / 311 | 720 / 720 | 301 / 311 | 0 | 0 | ties at random |
| pods stay Binding | `tie+rank+fit+sg+queue+retry+region` | 18 | 53 / 53 | 0 / 0 | 321 / 321 | 720 / 720 | 321 / 321 | 0 | 0 | 0 of 360 |
| a pod deleted after session 8 | `rank` | 144 | 547 / 548 | 37 / 31 | 3266 / 3352 | 2270 / 2296 | 3266 / 3352 | 3 | 0 | ties at random |
| a pod deleted after session 8 | `tie+rank` | 144 | 564 / 566 | 42 / 42 | 3395 / 3395 | 2293 / 2293 | 3395 / 3395 | 2 | 0 | 2 of 2880 |
| a pod deleted after session 8 | `rank+fit` | 144 | 557 / 553 | 38 / 33 | 3255 / 3254 | 2258 / 2259 | 3255 / 3254 | 5 | 0 | ties at random |
| a pod deleted after session 8 | `tie+rank+fit` | 144 | 572 / 576 | 44 / 44 | 3389 / 3389 | 2263 / 2263 | 3389 / 3389 | 4 | 0 | 4 of 2880 |
| a pod deleted after session 8 | `tie+rank+fit+sg` | 144 | 574 / 578 | 44 / 44 | 3279 / 3279 | 2227 / 2227 | 3279 / 3279 | 4 | 0 | 4 of 2880 |
| a pod deleted after session 8 | `tie+rank+fit+sg+queue` | 144 | 560 / 564 | 43 / 43 | 3317 / 3317 | 2258 / 2258 | 3317 / 3317 | 4 | 0 | 4 of 2880 |
| a pod deleted after session 8 | `rank+fit+sg+queue+retry` | 144 | 564 / 555 | 45 / 37 | 3209 / 3150 | 2219 / 2204 | 3209 / 3150 | 6 | 0 | ties at random |
| a pod deleted after session 8 | `tie+rank+fit+sg+queue+retry` | 144 | 565 / 570 | 49 / 49 | 3177 / 3177 | 2218 / 2218 | 3177 / 3177 | 5 | 0 | 5 of 2880 |
| a pod deleted after session 8 | `rank+region` | 36 | 97 / 101 | 0 / 0 | 693 / 663 | 422 / 425 | 693 / 663 | 0 | 0 | ties at random |
| a pod deleted after session 8 | `tie+rank+region` | 36 | 100 / 100 | 0 / 0 | 718 / 718 | 422 / 422 | 718 / 718 | 0 | 0 | 0 of 720 |
| a pod deleted after session 8 | `rank+fit+region` | 36 | 102 / 101 | 0 / 0 | 671 / 698 | 422 / 424 | 671 / 698 | 0 | 0 | ties at random |
| a pod deleted after session 8 | `tie+rank+fit+region` | 36 | 100 / 100 | 0 / 0 | 637 / 637 | 422 / 422 | 637 / 637 | 0 | 0 | 0 of 720 |
| a pod deleted after session 8 | `tie+rank+fit+sg+region` | 36 | 90 / 90 | 0 / 0 | 641 / 641 | 420 / 420 | 641 / 641 | 0 | 0 | 0 of 720 |
| a pod deleted after session 8 | `tie+rank+fit+sg+queue+region` | 36 | 90 / 90 | 0 / 0 | 641 / 641 | 420 / 420 | 641 / 641 | 0 | 0 | 0 of 720 |
| a pod deleted after session 8 | `rank+fit+sg+queue+retry+region` | 36 | 93 / 95 | 0 / 2 | 710 / 763 | 437 / 438 | 710 / 763 | 0 | 0 | ties at random |
| a pod deleted after session 8 | `tie+rank+fit+sg+queue+retry+region` | 36 | 90 / 90 | 0 / 0 | 643 / 643 | 420 / 420 | 643 / 643 | 0 | 0 | 0 of 720 |
| a pod deleted after every session | `rank` | 96 | 382 / 390 | 23 / 23 | 1676 / 1706 | 1030 / 1030 | 1676 / 1706 | 9 | 0 | ties at random |
| a pod deleted after every session | `tie+rank` | 96 | 389 / 397 | 27 / 27 | 1713 / 1713 | 1031 / 1031 | 1713 / 1713 | 8 | 0 | 8 of 1920 |
| a pod deleted after every session | `rank+fit` | 96 | 391 / 394 | 30 / 33 | 1692 / 1775 | 1048 / 1045 | 1692 / 1775 | 4 | 0 | ties at random |
| a pod deleted after every session | `tie+rank+fit` | 96 | 389 / 393 | 27 / 27 | 1703 / 1703 | 1031 / 1031 | 1703 / 1703 | 4 | 0 | 4 of 1920 |
| a pod deleted after every session | `tie+rank+fit+sg` | 96 | 388 / 392 | 27 / 27 | 1695 / 1695 | 1027 / 1027 | 1695 / 1695 | 4 | 0 | 4 of 1920 |
| a pod deleted after every session | `tie+rank+fit+sg+queue` | 96 | 380 / 383 | 27 / 27 | 1509 / 1509 | 1025 / 1025 | 1509 / 1509 | 3 | 0 | 3 of 1920 |
| a pod deleted after every session | `rank+fit+sg+queue+retry` | 96 | 371 / 368 | 25 / 19 | 1451 / 1425 | 1016 / 1020 | 1451 / 1425 | 3 | 0 | ties at random |
| a pod deleted after every session | `tie+rank+fit+sg+queue+retry` | 96 | 374 / 377 | 27 / 27 | 1435 / 1435 | 1017 / 1017 | 1435 / 1435 | 3 | 0 | 3 of 1920 |
| a pod deleted after every session | `rank+region` | 24 | 89 / 93 | 1 / 8 | 438 / 408 | 312 / 312 | 438 / 408 | 0 | 0 | ties at random |
| a pod deleted after every session | `tie+rank+region` | 24 | 87 / 88 | 2 / 2 | 439 / 439 | 312 / 312 | 439 / 439 | 1 | 0 | 1 of 480 |
| a pod deleted after every session | `rank+fit+region` | 24 | 88 / 94 | 2 / 5 | 422 / 440 | 312 / 312 | 422 / 440 | 1 | 0 | ties at random |
| a pod deleted after every session | `tie+rank+fit+region` | 24 | 87 / 88 | 2 / 2 | 444 / 444 | 312 / 312 | 444 / 444 | 1 | 0 | 1 of 480 |
| a pod deleted after every session | `tie+rank+fit+sg+region` | 24 | 87 / 88 | 2 / 2 | 444 / 444 | 312 / 312 | 444 / 444 | 1 | 0 | 1 of 480 |
| a pod deleted after every session | `tie+rank+fit+sg+queue+region` | 24 | 87 / 88 | 2 / 2 | 444 / 444 | 312 / 312 | 444 / 444 | 1 | 0 | 1 of 480 |
| a pod deleted after every session | `rank+fit+sg+queue+retry+region` | 24 | 90 / 97 | 2 / 6 | 423 / 438 | 314 / 314 | 423 / 438 | 1 | 0 | ties at random |
| a pod deleted after every session | `tie+rank+fit+sg+queue+retry+region` | 24 | 92 / 93 | 3 / 3 | 434 / 434 | 314 / 314 | 434 / 434 | 1 | 0 | 1 of 480 |
| a pod deleted and back every session | `rank` | 96 | 602 / 633 | 8 / 8 | 3222 / 3190 | 1105 / 1108 | 3222 / 3190 | 23 | 0 | ties at random |
| a pod deleted and back every session | `tie+rank` | 96 | 622 / 645 | 11 / 11 | 3394 / 3394 | 1121 / 1121 | 3394 / 3394 | 23 | 0 | 23 of 1920 |
| a pod deleted and back every session | `rank+fit` | 96 | 625 / 628 | 12 / 11 | 3409 / 3248 | 1122 / 1108 | 3409 / 3248 | 20 | 0 | ties at random |
| a pod deleted and back every session | `tie+rank+fit` | 96 | 622 / 642 | 11 / 11 | 3402 / 3402 | 1121 / 1121 | 3402 / 3402 | 20 | 0 | 20 of 1920 |
| a pod deleted and back every session | `tie+rank+fit+sg` | 96 | 620 / 640 | 11 / 11 | 3397 / 3397 | 1117 / 1117 | 3397 / 3397 | 20 | 0 | 20 of 1920 |
| a pod deleted and back every session | `tie+rank+fit+sg+queue` | 96 | 608 / 609 | 11 / 11 | 3145 / 3145 | 1115 / 1115 | 3145 / 3145 | 1 | 0 | 1 of 1920 |
| a pod deleted and back every session | `rank+fit+sg+queue+retry` | 96 | 593 / 590 | 10 / 9 | 2926 / 2951 | 1111 / 1114 | 2926 / 2951 | 2 | 0 | ties at random |
| a pod deleted and back every session | `tie+rank+fit+sg+queue+retry` | 96 | 601 / 602 | 11 / 11 | 2967 / 2967 | 1097 / 1097 | 2967 / 2967 | 1 | 0 | 1 of 1920 |
| a pod deleted and back every session | `rank+region` | 24 | 147 / 148 | 0 / 0 | 683 / 596 | 317 / 317 | 683 / 596 | 6 | 0 | ties at random |
| a pod deleted and back every session | `tie+rank+region` | 24 | 153 / 159 | 0 / 0 | 759 / 759 | 328 / 328 | 759 / 759 | 6 | 0 | 6 of 480 |
| a pod deleted and back every session | `rank+fit+region` | 24 | 148 / 151 | 0 / 0 | 696 / 691 | 317 / 317 | 696 / 691 | 1 | 0 | ties at random |
| a pod deleted and back every session | `tie+rank+fit+region` | 24 | 158 / 158 | 0 / 0 | 782 / 782 | 328 / 328 | 782 / 782 | 0 | 0 | 0 of 480 |
| a pod deleted and back every session | `tie+rank+fit+sg+region` | 24 | 158 / 158 | 0 / 0 | 782 / 782 | 328 / 328 | 782 / 782 | 0 | 0 | 0 of 480 |
| a pod deleted and back every session | `tie+rank+fit+sg+queue+region` | 24 | 158 / 158 | 0 / 0 | 782 / 782 | 328 / 328 | 782 / 782 | 0 | 0 | 0 of 480 |
| a pod deleted and back every session | `rank+fit+sg+queue+retry+region` | 24 | 129 / 153 | 0 / 0 | 509 / 615 | 310 / 314 | 509 / 615 | 1 | 0 | ties at random |
| a pod deleted and back every session | `tie+rank+fit+sg+queue+retry+region` | 24 | 147 / 148 | 0 / 0 | 613 / 613 | 314 / 314 | 613 / 613 | 1 | 0 | 1 of 480 |
| job cache, records expire every 5 sessions | `rank` | 72 | 398 / 399 | 187 / 187 | 2664 / 2625 | 1238 / 1232 | 2664 / 2625 | 0 | 0 | ties at random |
| job cache, records expire every 5 sessions | `tie+rank` | 72 | 410 / 410 | 203 / 203 | 2740 / 2740 | 1224 / 1224 | 2740 / 2740 | 0 | 0 | 0 of 1440 |
| job cache, records expire every 5 sessions | `rank+fit` | 72 | 389 / 394 | 180 / 186 | 2670 / 2723 | 1233 / 1232 | 2670 / 2723 | 0 | 0 | ties at random |
| job cache, records expire every 5 sessions | `tie+rank+fit` | 72 | 402 / 402 | 195 / 195 | 2731 / 2731 | 1224 / 1224 | 2731 / 2731 | 0 | 0 | 0 of 1440 |
| job cache, records expire every 5 sessions | `tie+rank+fit+sg` | 72 | 398 / 398 | 186 / 186 | 2550 / 2550 | 1170 / 1170 | 2550 / 2550 | 0 | 0 | 0 of 1440 |
| job cache, records expire every 5 sessions | `tie+rank+fit+sg+queue` | 72 | 403 / 403 | 191 / 191 | 2531 / 2531 | 1170 / 1170 | 2531 / 2531 | 0 | 0 | 0 of 1440 |
| job cache, records expire every 5 sessions | `rank+fit+sg+queue+retry` | 72 | 377 / 377 | 165 / 167 | 2420 / 2418 | 1170 / 1169 | 2420 / 2418 | 0 | 0 | ties at random |
| job cache, records expire every 5 sessions | `tie+rank+fit+sg+queue+retry` | 72 | 387 / 387 | 175 / 175 | 2450 / 2450 | 1170 / 1170 | 2450 / 2450 | 0 | 0 | 0 of 1440 |
| job cache, records expire every 5 sessions | `rank+region` | 18 | 100 / 106 | 52 / 59 | 686 / 727 | 310 / 310 | 686 / 727 | 0 | 0 | ties at random |
| job cache, records expire every 5 sessions | `tie+rank+region` | 18 | 94 / 94 | 46 / 46 | 689 / 689 | 310 / 310 | 689 / 689 | 0 | 0 | 0 of 360 |
| job cache, records expire every 5 sessions | `rank+fit+region` | 18 | 95 / 98 | 48 / 51 | 688 / 719 | 310 / 310 | 688 / 719 | 0 | 0 | ties at random |
| job cache, records expire every 5 sessions | `tie+rank+fit+region` | 18 | 94 / 94 | 46 / 46 | 700 / 700 | 310 / 310 | 700 / 700 | 0 | 0 | 0 of 360 |
| job cache, records expire every 5 sessions | `tie+rank+fit+sg+region` | 18 | 95 / 95 | 46 / 46 | 572 / 572 | 292 / 292 | 572 / 572 | 0 | 0 | 0 of 360 |
| job cache, records expire every 5 sessions | `tie+rank+fit+sg+queue+region` | 18 | 95 / 95 | 46 / 46 | 572 / 572 | 292 / 292 | 572 / 572 | 0 | 0 | 0 of 360 |
| job cache, records expire every 5 sessions | `rank+fit+sg+queue+retry+region` | 18 | 82 / 89 | 33 / 39 | 521 / 480 | 274 / 274 | 521 / 480 | 0 | 0 | ties at random |
| job cache, records expire every 5 sessions | `tie+rank+fit+sg+queue+retry+region` | 18 | 80 / 80 | 30 / 30 | 490 / 490 | 274 / 274 | 490 / 490 | 0 | 0 | 0 of 360 |
