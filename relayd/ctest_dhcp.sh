#!/bin/sh
# Downstream DHCP client simulation: veth in netns, no IP assigned, raw DHCP only.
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
sleep 1
ip netns exec ctest python3 /tmp/ctest_dhcp.py
rc=$?
echo "=== board table 16801 ==="
ip route show table 16801
echo "=== board neigh ==="
ip neigh show
ip netns del ctest 2>/dev/null || true
ip link del vtest 2>/dev/null || true
exit $rc