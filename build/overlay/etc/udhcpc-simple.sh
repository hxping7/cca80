#!/bin/sh
# minimal udhcpc hook script
case "$1" in
deconfig)
	ip addr flush dev "$interface" 2>/dev/null
	ip link set "$interface" up
	;;
renew|bound)
	ip addr flush dev "$interface" 2>/dev/null
	ip addr add "$ip/$mask" ${broadcast:+broadcast $broadcast} dev "$interface"
	if [ -n "$router" ]; then
		ip route del default 2>/dev/null
		for r in $router; do ip route add default via "$r" dev "$interface"; done
	fi
	[ -n "$dns" ] && { : > /etc/resolv.conf; for d in $dns; do echo "nameserver $d" >> /etc/resolv.conf; done; }
	;;
esac
exit 0