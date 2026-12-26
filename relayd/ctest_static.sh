#!/bin/sh
set -x
ip netns del ctest 2>/dev/null || true
ip link del vtest 2>/dev/null || true
ip netns add ctest
ip link add vtest type veth peer name ctest0
ip link set ctest0 netns ctest
ip netns exec ctest ip link set lo up
ip netns exec ctest ip link set ctest0 address 02:00:00:00:02:00
ip netns exec ctest ip link set ctest0 up
ip -d link set vtest master br0
ip link set vtest up

ip netns exec ctest ip addr add 192.168.1.200/24 dev ctest0
ip netns exec ctest ip route add default via 192.168.1.254

echo "=== client ping gw ==="
ip netns exec ctest ping -c 3 -W 1 192.168.1.254 || true
echo "=== client ping mgmt .253 ==="
ip netns exec ctest ping -c 3 -W 1 192.168.1.253 || true
echo "=== client ping 223.5.5.5 ==="
ip netns exec ctest ping -c 3 -W 1 223.5.5.5 || true
echo "=== board rules/routes ==="
ip rule
ip route show table 16801
ip route show table 16802
echo "=== board neigh ==="
ip neigh show
echo "=== bridge ==="
bridge link show

ip netns del ctest 2>/dev/null || true
ip link del vtest 2>/dev/null || true
sleep 1
echo "=== cleaned ==="
bridge link show