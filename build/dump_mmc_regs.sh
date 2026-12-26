#!/bin/bash
cd /home/hxp/cca80/linux-6.12.y
grep -rn "allocated mmc-pwrseq" -B 25 -A 25 drivers/mmc/core/pwrseq.c | head -80