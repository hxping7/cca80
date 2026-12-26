#include <linux/module.h>
#include <linux/netdevice.h>
#include <linux/rtnetlink.h>
#include <linux/notifier.h>
#include <linux/workqueue.h>
#include <linux/jiffies.h>
#include <net/net_namespace.h>

static struct delayed_work allow_bridge_poll;
static int poll_count;

static void allow_bridge_clear(struct net_device *dev)
{
	if (dev && strcmp(dev->name, "wlan0") == 0 &&
	    (dev->priv_flags & IFF_DONT_BRIDGE)) {
		dev->priv_flags &= ~IFF_DONT_BRIDGE;
		pr_info("allow_wifi_bridge: cleared IFF_DONT_BRIDGE on %s\n", dev->name);
	}
}

static int allow_bridge_notify(struct notifier_block *nb,
			       unsigned long event, void *ptr)
{
	struct net_device *dev = netdev_notifier_info_to_dev(ptr);

	if (event == NETDEV_REGISTER || event == NETDEV_POST_INIT ||
	    event == NETDEV_PRE_UP || event == NETDEV_UP ||
	    event == NETDEV_CHANGE)
		allow_bridge_clear(dev);
	return NOTIFY_DONE;
}

static struct notifier_block allow_bridge_nb = {
	.notifier_call = allow_bridge_notify,
};

static void allow_bridge_poll_fn(struct work_struct *work)
{
	struct net_device *dev;

	rtnl_lock();
	dev = dev_get_by_name(&init_net, "wlan0");
	if (dev) {
		allow_bridge_clear(dev);
		dev_put(dev);
	}
	rtnl_unlock();

	/* keep watching for ~60s after load to cover late wlan0 creation */
	if (++poll_count < 600)
		schedule_delayed_work(&allow_bridge_poll, msecs_to_jiffies(100));
}

static int __init allow_bridge_init(void)
{
	struct net_device *dev;

	register_netdevice_notifier(&allow_bridge_nb);
	INIT_DELAYED_WORK(&allow_bridge_poll, allow_bridge_poll_fn);

	rtnl_lock();
	dev = dev_get_by_name(&init_net, "wlan0");
	if (dev) {
		allow_bridge_clear(dev);
		dev_put(dev);
	}
	rtnl_unlock();

	schedule_delayed_work(&allow_bridge_poll, msecs_to_jiffies(100));
	pr_info("allow_wifi_bridge: loaded\n");
	return 0;
}

static void __exit allow_bridge_exit(void)
{
	unregister_netdevice_notifier(&allow_bridge_nb);
	cancel_delayed_work_sync(&allow_bridge_poll);
	pr_info("allow_wifi_bridge: unloaded\n");
}

module_init(allow_bridge_init);
module_exit(allow_bridge_exit);

MODULE_LICENSE("GPL");
MODULE_DESCRIPTION("Clear IFF_DONT_BRIDGE on wlan0 so 3-addr STA can join br0");