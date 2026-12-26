# keymon - CC-A80 按键/GPIO 检测工具
#
#   wsl bash build.sh    交叉编译 (arm-linux-gnueabihf-gcc -static)
#   wsl bash deploy.sh   推送到板端 192.168.1.253:/usr/local/bin/keymon
#   make clean

CC ?= arm-linux-gnueabihf-gcc
CFLAGS ?= -O2 -Wall -Wextra

all: keymon

keymon: keymon.c
	$(CC) $(CFLAGS) -static -o $@ $<

clean:
	rm -f keymon

.PHONY: all clean