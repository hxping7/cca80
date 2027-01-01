'use strict';
/*
 * Fake root helper for CC-A80 panel integration tests.
 *
 * Invoked through FIREROUTER_HELPER_PREFIX as:
 *   <node> <this-script> <helper-command> [args...]
 *
 * Every invocation is appended as a JSON line to the file in
 * env FIREROUTER_TEST_HELPER_LOG so the test suite can assert that the panel
 * forwarded the expected arguments to the helper.
 *
 * Responses follow CONTRACT.md section 4 helper protocol:
 *   stdout: single JSON object; non-zero exit on failure.
 */

const fs = require('fs');
const path = require('path');
const crypto = require('crypto');

function emit(code, obj) {
  process.stdout.write(JSON.stringify(obj) + '\n');
  process.exit(code);
}

function main() {
  let argv = process.argv.slice(2);

  // Tolerate a duplicate script argument: if the backend builds the command
  // as <prefix fields> + <helperBin> + <args> (helperBin being this very
  // script), the script path may appear twice. Drop the leading duplicate.
  if (argv.length && /\.cjs$/i.test(argv[0])) argv = argv.slice(1);

  const logPath = process.env.FIREROUTER_TEST_HELPER_LOG;
  const record = { ts: new Date().toISOString(), argv };
  if (logPath) {
    try {
      fs.appendFileSync(logPath, JSON.stringify(record) + '\n', { encoding: 'utf8' });
    } catch (_) {
      /* logging is best-effort; helper must still answer */
    }
  }

  const cmd = argv[0];
  const args = argv.slice(1);
  const opt = (k) => {
    const i = args.indexOf(k);
    return i >= 0 && i + 1 < args.length ? args[i + 1] : null;
  };
  const b64 = (v) => (v == null ? '' : Buffer.from(String(v), 'base64').toString('utf8'));

  const pending = (over = {}) => ({
    pending_id: 'test-pending-' + Math.random().toString(16).slice(2, 10),
    expires_at: new Date(Date.now() + 120000).toISOString(),
    ...over,
  });

  const btStatus = (over = {}) => ({
    available: true,
    powered: true,
    discovering: false,
    address: '00:11:22:33:44:55',
    name: 'CCA80',
    hci: 'hci0',
    ...over,
  });
  const btDevices = (mac, over = {}) => [{
    mac, name: 'BT Speaker', paired: false, connected: false, ...over,
  }];
  const btActionFail = (mac, code, message) => {
    if (mac === '66:77:88:99:AA:99') return { code, message };
    if (mac === '66:77:88:99:AA:98') return { code: 'bt_unknown_failure', message: '未知 helper 故障' };
    return null;
  };

  // ---- fake SSH state (persisted to FIREROUTER_FAKE_SSH_STATE when set) ----
  const sshPath = process.env.FIREROUTER_FAKE_SSH_STATE || '';
  const sshHostFp = 'SHA256:' + crypto.createHash('sha256').update('cca80-fake-host-key').digest('base64').replace(/=+$/, '');
  const sshDefaults = () => ({
    supported: process.env.FIREROUTER_FAKE_SSH_SUPPORTED !== '0',
    active: true,
    enabled: true,
    port: 22,
    permit_root_login: 'yes',
    password_authentication: true,
    pubkey_authentication: true,
    managed: false,
    root_password_set: true,
    authorized_keys: [],
    host_fingerprints: [{ type: 'ED25519', fingerprint: sshHostFp, comment: '' }],
  });
  const loadSSHState = () => {
    if (sshPath) {
      try { return { ...sshDefaults(), ...JSON.parse(fs.readFileSync(sshPath, 'utf8')) }; } catch (_) {}
    }
    return sshDefaults();
  };
  const saveSSHState = (st) => {
    if (!sshPath) return;
    try { fs.writeFileSync(sshPath, JSON.stringify(st, null, 2), 'utf8'); } catch (_) {}
  };
  const sshStatus = (st) => {
    const out = {
      supported: !!st.supported,
      service: 'ssh.service',
      active: !!st.active,
      enabled: !!st.enabled,
      port: Number(st.port) || 22,
      permit_root_login: st.permit_root_login || 'prohibit-password',
      password_authentication: !!st.password_authentication,
      pubkey_authentication: !!st.pubkey_authentication,
      managed: !!st.managed,
      config_file: '/etc/ssh/sshd_config.d/10-firerouter-panel.conf',
      root_password_set: !!st.root_password_set,
      authorized_keys: Array.isArray(st.authorized_keys) ? st.authorized_keys : [],
      host_fingerprints: Array.isArray(st.host_fingerprints) ? st.host_fingerprints : [],
    };
    if (!st.supported) out.error = '未安装 openssh-server（未找到 sshd）';
    return out;
  };
  const sshKeyInfo = (line) => {
    const raw = String(line || '').trim();
    const fields = raw.split(/\s+/);
    if (fields.length < 2) throw new Error('公钥格式非法：需要 “密钥类型 Base64 [注释]”');
    const type = fields[0];
    const blob = Buffer.from(fields[1], 'base64');
    if (!blob.length) throw new Error('公钥 Base64 解码失败');
    const fp = 'SHA256:' + crypto.createHash('sha256').update(blob).digest('base64').replace(/=+$/, '');
    let bits = 256;
    if (type === 'ssh-rsa') bits = 2048;
    else if (type === 'ecdsa-sha2-nistp384') bits = 384;
    else if (type === 'ecdsa-sha2-nistp521') bits = 521;
    else if (type !== 'ssh-ed25519' && !type.startsWith('ecdsa-sha2-') && type !== 'sk-ssh-ed25519@openssh.com') {
      throw new Error('不支持的公钥类型: ' + type);
    }
    return { type, bits, fingerprint: fp, comment: fields.slice(2).join(' ') };
  };
  const sshBool = (v) => v === 'true' || v === '1';
  const sshMutate = (fn) => {
    const st = loadSSHState();
    const out = fn(st);
    saveSSHState(st);
    return out;
  };

  // ---- fake unified share state (Samba + WebDAV) ----
  const sharesPath = process.env.FIREROUTER_FAKE_SHARES_STATE || '';
  const sharesDefaults = () => ({
    samba_supported: process.env.FIREROUTER_FAKE_SAMBA_SUPPORTED !== '0',
    webdav_supported: process.env.FIREROUTER_FAKE_WEBDAV_SUPPORTED !== '0',
    samba_enabled: false,
    webdav_enabled: false,
    webdav_port: 8081,
    config_file: '/etc/firerouter/shares/config.json',
    users: [],
    shares: [],
  });
  const loadSharesState = () => {
    if (sharesPath) {
      try {
        const raw = JSON.parse(fs.readFileSync(sharesPath, 'utf8'));
        const d = sharesDefaults();
        return { ...d, ...raw, samba_supported: d.samba_supported, webdav_supported: d.webdav_supported };
      } catch (_) {}
    }
    return sharesDefaults();
  };
  const saveSharesState = (st) => {
    if (!sharesPath) return;
    try { fs.writeFileSync(sharesPath, JSON.stringify(st, null, 2), 'utf8'); } catch (_) {}
  };
  const sharesStatus = (st) => ({
    samba_supported: !!st.samba_supported,
    samba_active: !!(st.samba_enabled && st.samba_supported),
    samba_enabled: !!st.samba_enabled,
    webdav_supported: !!st.webdav_supported,
    webdav_active: !!(st.webdav_enabled && st.webdav_supported),
    webdav_enabled: !!st.webdav_enabled,
    webdav_port: Number(st.webdav_port) || 8081,
    config_file: st.config_file || '/etc/firerouter/shares/config.json',
    users: (st.users || []).map((u) => ({ username: u.username, password_set: !!u.password_set })),
    shares: (st.shares || []).map((s) => ({ id: s.id, name: s.name, path: s.path, comment: s.comment || '', acl: { ...(s.acl || {}) } })),
  });
  const shareFail = (code, message) => emit(1, { ok: false, error: { code, message } });
  const sharesMutate = (fn) => {
    const st = loadSharesState();
    const out = fn(st);
    if (!out) return null;
    saveSharesState(st);
    return out;
  };

  // ---- fake network mode state (optional, persisted to FIREROUTER_FAKE_NET_STATE) ----
  const netPath = process.env.FIREROUTER_FAKE_NET_STATE || '';
  const netDefaults = () => ({
    network_mode: process.env.FIREROUTER_FAKE_NETWORK_MODE === 'wired_ap' ? 'wired_ap' : 'wifi_sta_relayd',
    ap_configured: false,
    ap_active: false,
    ap_ssid: '',
    ap_channel: 0,
    ap_hidden: false,
    ap_password_set: false,
  });
  const loadNetState = () => {
    let raw = {};
    if (netPath) {
      try { raw = JSON.parse(fs.readFileSync(netPath, 'utf8')) || {}; } catch (_) {}
    }
    const d = netDefaults();
    const mode = (raw.network_mode || d.network_mode) === 'wired_ap' ? 'wired_ap' : 'wifi_sta_relayd';
    const apOn = mode === 'wired_ap';
    return {
      network_mode: mode,
      ap_configured: raw.ap_configured != null ? !!raw.ap_configured : apOn,
      ap_active: raw.ap_active != null ? !!raw.ap_active : apOn,
      ap_ssid: raw.ap_ssid != null ? String(raw.ap_ssid) : (apOn ? 'FireRouter-AP' : ''),
      ap_channel: Number(raw.ap_channel) || (apOn ? 6 : 0),
      ap_hidden: !!raw.ap_hidden,
      ap_password_set: raw.ap_password_set != null ? !!raw.ap_password_set : apOn,
    };
  };
  const saveNetState = (st) => {
    if (!netPath) return;
    try { fs.writeFileSync(netPath, JSON.stringify(st, null, 2), 'utf8'); } catch (_) {}
  };

  switch (cmd) {
    case 'wifi-scan':
      return emit(0, {
        ok: true,
        networks: [
          { ssid: 'PHICOMM_9F', bssid: 'aa:bb:cc:dd:ee:01', signal: -42, channel: 6, freq_mhz: 2437, security: 'wpa2', connected: true },
          { ssid: 'Guest-2.4', bssid: 'aa:bb:cc:dd:ee:02', signal: -65, channel: 11, freq_mhz: 2462, security: 'wpa2', connected: false },
        ],
      });

    case 'wifi-status': {
      const net = loadNetState();
      if (net.network_mode === 'wired_ap') {
        return emit(0, {
          ok: true,
          status: {
            interface: 'wlan0',
            connected: false,
            ssid: '',
            bssid: '',
            freq_mhz: 0,
            signal_dbm: null,
            ip: '',
            gateway: '',
            dns: [],
            network_mode: 'wired_ap',
            ap_active: net.ap_active,
            ap_configured: net.ap_configured,
            ap_ssid: net.ap_ssid,
            ap_channel: net.ap_channel,
            ap_hidden: net.ap_hidden,
          },
        });
      }
      return emit(0, {
        ok: true,
        status: {
          interface: 'wlan0',
          connected: true,
          ssid: 'PHICOMM_9F',
          bssid: 'aa:bb:cc:dd:ee:01',
          freq_mhz: 2437,
          signal_dbm: -42,
          ip: '192.168.1.100',
          gateway: '192.168.1.254',
          dns: ['223.5.5.5'],
          network_mode: net.network_mode,
          ap_active: false,
          ap_configured: net.ap_configured,
        },
      });
    }

    case 'setup-status': {
      const net = loadNetState();
      const apOn = net.network_mode === 'wired_ap';
      const wifiConfigured = process.env.FIREROUTER_FAKE_WIFI_CONFIGURED !== '0';
      const wifiRequiredEnv = process.env.FIREROUTER_FAKE_WIFI_REQUIRED !== '0';
      const wifiRequired = apOn ? false : wifiRequiredEnv;
      const relaydEnv = process.env.FIREROUTER_FAKE_RELAYD_MODE !== '0';
      const relaydMode = apOn ? false : relaydEnv;
      const apSupported = process.env.FIREROUTER_FAKE_AP_SUPPORTED !== '0';
      const apStaSupported = process.env.FIREROUTER_FAKE_APSTA_SUPPORTED === '1';
      const ethPorts = (process.env.FIREROUTER_FAKE_ETHERNET_PORTS || 'eth0').split(',').map((s) => s.trim()).filter(Boolean);
      const apConfigured = apOn && net.ap_configured;
      const apActive = apOn && net.ap_active;
      const networkReady = apOn ? (apConfigured && apActive) : (wifiRequired ? wifiConfigured : true);
      const dhcpActive = apOn ? false : (relaydMode ? !wifiConfigured : process.env.FIREROUTER_FAKE_WIFI_CONFIGURED === '0');
      const routerSupported = process.env.FIREROUTER_FAKE_ROUTER_MODE_SUPPORTED === '1';
      return emit(0, {
        ok: true,
        profile_id: process.env.FIREROUTER_FAKE_PROFILE_ID || 'cubieboard4',
        profile_display_name: process.env.FIREROUTER_FAKE_PROFILE_NAME || 'CC-A80 (Cubieboard4)',
        wifi_required: wifiRequired,
        network_ready: networkReady,
        network_mode: net.network_mode,
        supported_modes: apSupported ? ['wifi_sta_relayd', 'wired_ap'] : ['wifi_sta_relayd'],
        wifi_ap_supported: apSupported,
        ap_sta_supported: apStaSupported,
        ap_sta_note: process.env.FIREROUTER_FAKE_APSTA_NOTE || '当前 AP6330 固件不支持 AP+STA 并发（iw interface add 返回 -95）；STA 上行时无法同时提供下游 SSID。',
        ap_configured: apConfigured,
        ap_active: apActive,
        ap_ssid: net.ap_ssid,
        ap_channel: net.ap_channel,
        ap_hidden: net.ap_hidden,
        ap_password_set: net.ap_password_set,
        ap_country_code: process.env.FIREROUTER_FAKE_AP_COUNTRY || 'CN',
        ap_channel_default: 6,
        ap_channel_max: 13,
        ethernet_ports: ethPorts,
        ethernet_port_count: ethPorts.length,
        router_mode_supported: routerSupported,
        router_mode_note: ethPorts.length >= 2
          ? (routerSupported ? '当前设备支持多网口路由模式。' : '当前构建尚未实现多网口路由模式（WAN/LAN 分流与 NAT）。')
          : (routerSupported ? '当前设备仅 1 个网口，不支持路由模式。' : '当前设备仅 1 个有线网口，只能使用有线 AP 模式；多网口路由模式需至少 2 个网口。'),
        wifi_configured: apOn ? false : wifiConfigured,
        wifi_connected: apOn ? false : process.env.FIREROUTER_FAKE_WIFI_CONNECTED !== '0',
        ssid: (!apOn && wifiConfigured) ? 'PHICOMM_9F' : '',
        wifi_ip: (!apOn && wifiConfigured) ? '192.168.1.100' : '',
        management_cidr: '192.168.1.253/24',
        management_ip: '192.168.1.253',
        management_interface: 'br0',
        relayd_mode: relaydMode,
        setup_dhcp_active: dhcpActive,
        relayd_active: relaydMode ? wifiConfigured : false,
        dhcp_server: {
          enabled: true, auto: true, active: dhcpActive,
          interface: 'br0', start: '192.168.1.200', end: '192.168.1.240',
          gateway: '192.168.1.253', dns: ['223.5.5.5', '114.114.114.114'],
        },
      });
    }

    case 'bt-status':
      return emit(0, { ok: true, status: btStatus() });

    case 'bt-power':
      return emit(0, {
        ok: true,
        status: btStatus({ powered: opt('--on') === 'true' }),
      });

    case 'bt-scan':
      return emit(0, {
        ok: true,
        devices: [{ mac: '66:77:88:99:aa:01', name: 'BT Speaker', paired: false, connected: false }],
        status: btStatus(),
      });

    case 'bt-pair': {
      const mac = opt('--mac');
      const fail = btActionFail(mac, 'bluetooth_pair_failed', '配对失败：设备不可用（not available）；请确认设备处于配对模式且在附近；需要输入配对码/人工确认的设备请用 SSH bluetoothctl 交互配对');
      if (fail) return emit(1, { ok: false, error: fail });
      return emit(0, {
        ok: true,
        devices: btDevices(mac, { paired: true, connected: false }),
        status: btStatus({ paired: true }),
        message: '配对成功，已自动信任',
      });
    }

    case 'bt-connect': {
      const mac = opt('--mac');
      const fail = btActionFail(mac, 'bluetooth_connect_failed', '连接失败：设备不可用（not available）；请确认设备已配对、已开启且在附近');
      if (fail) return emit(1, { ok: false, error: fail });
      return emit(0, {
        ok: true,
        devices: btDevices(mac, { paired: true, connected: true }),
        status: btStatus(),
        message: '连接成功',
      });
    }

    case 'bt-disconnect': {
      const mac = opt('--mac');
      const fail = btActionFail(mac, 'bluetooth_disconnect_failed', '断开失败：请确认设备当前已连接');
      if (fail) return emit(1, { ok: false, error: fail });
      return emit(0, {
        ok: true,
        devices: btDevices(mac, { paired: true, connected: false }),
        status: btStatus(),
        message: '已断开连接',
      });
    }

    case 'bt-remove': {
      const mac = opt('--mac');
      const fail = btActionFail(mac, 'bluetooth_remove_failed', '移除配对失败：设备不存在或未配对');
      if (fail) return emit(1, { ok: false, error: fail });
      return emit(0, {
        ok: true,
        devices: [],
        status: btStatus(),
        message: '已移除配对',
      });
    }

    case 'wifi-connect':
      // Echo decoded SSID in the log-friendly record; contract keeps base64 on argv.
      record.ssid_decoded = b64(opt('--ssid-b64'));
      record.password_decoded = b64(opt('--password-b64'));
      record.hidden = opt('--hidden') === 'true';
      if (logPath) {
        try { fs.appendFileSync(logPath, JSON.stringify(record) + '\n', { encoding: 'utf8' }); } catch (_) {}
      }
      // 从 AP 切回 WiFi STA 时，模拟生效后的模式状态（仅当配置了持久化文件）。
      {
        const net = loadNetState();
        net.network_mode = 'wifi_sta_relayd';
        net.ap_active = false;
        saveNetState(net);
      }
      return emit(0, { ok: true, ...pending() });

    case 'net-mode-set': {
      const mode = opt('--mode');
      const ssid = b64(opt('--ssid-b64'));
      const password = b64(opt('--password-b64'));
      const channel = Number(opt('--channel') || '6');
      const hidden = opt('--hidden') === 'true';
      record.ssid_decoded = ssid;
      record.password_decoded = password;
      record.mode = mode;
      record.channel = channel;
      record.hidden = hidden;
      if (logPath) {
        try { fs.appendFileSync(logPath, JSON.stringify(record) + '\n', { encoding: 'utf8' }); } catch (_) {}
      }
      if (mode !== 'wired_ap') {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: '当前仅支持 --mode wired_ap' } });
      }
      if (process.env.FIREROUTER_FAKE_AP_SUPPORTED === '0') {
        return emit(1, { ok: false, error: { code: 'wifi_ap_unsupported', message: '当前设备无线模块不支持 AP 模式' } });
      }
      if (!ssid || Buffer.byteLength(ssid, 'utf8') > 32) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: 'AP 名称（SSID）不能为空且不能超过 32 字节' } });
      }
      if (password.length < 8 || password.length > 63) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: 'AP 密码长度需为 8–63 位' } });
      }
      if (!Number.isInteger(channel) || channel < 1 || channel > 13) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: 'AP 信道需在 1–13 之间' } });
      }
      if (ssid === 'FAIL-AP') {
        return emit(1, { ok: false, error: { code: 'validation_failed', message: 'AP 启动校验失败，已自动回滚到原网络模式' } });
      }
      const st = loadNetState();
      st.network_mode = 'wired_ap';
      st.ap_configured = true;
      st.ap_active = true;
      st.ap_ssid = ssid;
      st.ap_channel = channel;
      st.ap_hidden = hidden;
      st.ap_password_set = true;
      saveNetState(st);
      return emit(0, {
        ok: true,
        ...pending({ action: 'mode', expires_at: new Date(Date.now() + 180000).toISOString(), target: 'AP：' + ssid, mode: 'wired_ap', ap_ssid: ssid, ap_channel: channel }),
      });
    }

    case 'extra-set': {
      const cidrs = (opt('--cidrs') || '').split(',').map((s) => s.trim()).filter(Boolean);
      if (cidrs.includes('192.168.1.253/24')) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: '不能与当前管理 IP 重复: 192.168.1.253/24' } });
      }
      return emit(0, { ok: true, ...pending({ target: cidrs.join(', ') || '无（清空额外地址）' }) });
    }

    case 'mgmt-set': {
      const cidr = opt('--cidr');
      if (!cidr || !/^\d+\.\d+\.\d+\.\d+\/(?:[0-9]|[12][0-9]|3[0-2])$/.test(cidr)) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: '非法管理 IP CIDR' } });
      }
      return emit(0, { ok: true, ...pending({ target: cidr }) });
    }

    case 'dhcp-set': {
      const enabledRaw = opt('--enabled');
      if (!['true', 'false'].includes(enabledRaw)) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: '缺少参数 --enabled true|false' } });
      }
      const enabled = enabledRaw === 'true';
      const start = (opt('--start') || '').trim();
      const end = (opt('--end') || '').trim();
      const ipv4 = /^\d{1,3}(?:\.\d{1,3}){3}$/;
      if ((start && !ipv4.test(start)) || (end && !ipv4.test(end))) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: 'DHCP 地址池必须是 IPv4 地址' } });
      }
      const finalStart = start || '192.168.1.200';
      const finalEnd = end || '192.168.1.240';
      if (enabled && finalStart > finalEnd) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: 'DHCP 地址池起始地址不能大于结束地址' } });
      }
      return emit(0, {
        ok: true,
        dhcp_server: {
          enabled, auto: false, active: enabled, interface: 'br0',
          start: finalStart, end: finalEnd, gateway: '192.168.1.253',
          dns: ['223.5.5.5', '114.114.114.114'],
        },
        settings: {
          management_cidr: '192.168.1.253/24', extra_addresses: [],
          dhcp_server: { enabled, auto: false, start: finalStart, end: finalEnd, gateway: '192.168.1.253', dns: ['223.5.5.5', '114.114.114.114'] },
        },
        message: 'DHCP 设置已保存',
      });
    }

    case 'dhcp-reconcile':
      return emit(0, {
        ok: true,
        dhcp_server: { enabled: true, auto: true, active: false, interface: 'br0', start: '192.168.1.200', end: '192.168.1.240', gateway: '192.168.1.253', dns: ['223.5.5.5', '114.114.114.114'] },
      });

    case 'net-confirm':
      return emit(0, { ok: true });

    case 'net-rollback':
      return emit(0, { ok: true, skipped: true });

    case 'ota-status': {
      const supported = process.env.FIREROUTER_FAKE_OTA_SUPPORTED !== '0';
      return emit(0, {
        ok: true,
        supported,
        pending_armed: process.env.FIREROUTER_FAKE_OTA_ARMED === '1',
        free_bytes: Number(process.env.FIREROUTER_FAKE_OTA_FREE_BYTES || String(5 * 1024 * 1024 * 1024)),
        disk_bytes: Number(process.env.FIREROUTER_FAKE_OTA_DISK_BYTES || '7818182656'),
      });
    }

    case 'ota-arm': {
      const sha = (opt('--sha256') || '').toLowerCase();
      const size = Number(opt('--size') || '0');
      const imgSha = (opt('--img-sha256') || '').toLowerCase();
      const imgSize = Number(opt('--img-size') || '0');
      const hex64 = (v) => /^[0-9a-f]{64}$/.test(v);
      if (!hex64(sha)) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: '--sha256 需为 64 位十六进制字符串' } });
      }
      if (!(size > 0) || !hex64(imgSha) || !(imgSize > 0)) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: '--size/--img-sha256/--img-size 参数非法' } });
      }
      if (sha === 'f'.repeat(64)) {
        return emit(1, { ok: false, error: { code: 'ota_pending_exists', message: '已存在待执行的固件写入标记' } });
      }
      if (sha === '0'.repeat(64)) {
        return emit(1, { ok: false, error: { code: 'ota_sha_mismatch', message: '暂存固件 sha256 与声明不一致' } });
      }
      return emit(0, {
        ok: true, sha256: sha, size, img_sha256: imgSha, img_size: imgSize,
        message: '已写入升级标记；重启后将由 initramfs 校验并写入 eMMC',
      });
    }

    case 'ota-disarm':
      return emit(0, { ok: true, pending_armed: false, message: '已解除固件写入标记' });

    case 'ota-reboot':
      return emit(0, { ok: true, rebooting: true, message: '系统即将重启' });

    case 'ssh-status': {
      const st = loadSSHState();
      return emit(0, { ok: true, status: sshStatus(st) });
    }

    case 'ssh-config-set': {
      const port = Number(opt('--port'));
      const permit = opt('--permit-root-login');
      const passAuth = opt('--password-auth');
      const pubAuth = opt('--pubkey-auth');
      if (!Number.isInteger(port) || port < 1 || port > 65535 || port === 80 || port === 1883 || port === 8090) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: 'SSH 端口非法或与系统服务冲突' } });
      }
      if (!['yes', 'no', 'prohibit-password'].includes(permit)) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: 'PermitRootLogin 仅支持 prohibit-password / yes / no' } });
      }
      if (!['true', 'false'].includes(passAuth) || !['true', 'false'].includes(pubAuth)) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: '布尔参数仅支持 true/false' } });
      }
      if (port === 2223) {
        return emit(1, { ok: false, error: { code: 'ssh_validation_failed', message: 'sshd 配置校验失败，已恢复原配置：fake sshd -t failure' } });
      }
      if (!loadSSHState().supported) {
        return emit(1, { ok: false, error: { code: 'ssh_unsupported', message: '未安装 openssh-server（未找到 sshd）' } });
      }
      const out = sshMutate((st) => {
        st.port = port;
        st.permit_root_login = permit;
        st.password_authentication = sshBool(passAuth);
        st.pubkey_authentication = sshBool(pubAuth);
        st.managed = true;
        return { ok: true, status: sshStatus(st), message: 'SSH 配置已保存并生效' };
      });
      return emit(0, out);
    }

    case 'ssh-authorized-add': {
      const text = b64(opt('--keys-b64'));
      if (!text || text.length > 65536) {
        return emit(1, { ok: false, error: { code: 'ssh_invalid_key', message: '公钥内容为空或超过 64 KiB' } });
      }
      let entries;
      try {
        entries = text.split('\n').map((s) => s.trim()).filter((s) => s && !s.startsWith('#')).map(sshKeyInfo);
      } catch (e) {
        return emit(1, { ok: false, error: { code: 'ssh_invalid_key', message: e.message } });
      }
      if (!entries.length) {
        return emit(1, { ok: false, error: { code: 'ssh_invalid_key', message: '未找到有效公钥' } });
      }
      const out = sshMutate((st) => {
        if (!st.supported) return null;
        st.authorized_keys = Array.isArray(st.authorized_keys) ? st.authorized_keys : [];
        let added = 0;
        let skipped = 0;
        for (const e of entries) {
          if (st.authorized_keys.some((k) => k.fingerprint === e.fingerprint)) skipped++;
          else { st.authorized_keys.push(e); added++; }
        }
        const msg = added === 0 && skipped > 0 ? '公钥已存在，未重复添加' : `已添加 ${added} 个公钥${skipped ? `，跳过 ${skipped} 个重复公钥` : ''}`;
        return { ok: true, status: sshStatus(st), added, skipped, message: msg };
      });
      if (!out) return emit(1, { ok: false, error: { code: 'ssh_unsupported', message: '未安装 openssh-server（未找到 sshd）' } });
      return emit(0, out);
    }

    case 'ssh-authorized-remove': {
      const fp = (opt('--fingerprint') || '').trim();
      if (!/^SHA256:[A-Za-z0-9+/]{43}$/.test(fp)) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: '指纹需为 SHA256: 加 43 位 Base64（无填充）格式' } });
      }
      const out = sshMutate((st) => {
        const list = Array.isArray(st.authorized_keys) ? st.authorized_keys : [];
        const idx = list.findIndex((k) => k.fingerprint === fp);
        if (idx < 0) return null;
        list.splice(idx, 1);
        st.authorized_keys = list;
        return { ok: true, status: sshStatus(st), removed: 1, message: '已删除 SSH 公钥' };
      });
      if (!out) return emit(1, { ok: false, error: { code: 'ssh_key_not_found', message: '未找到该公钥（可能已被删除）' } });
      return emit(0, out);
    }

    case 'ssh-service': {
      const action = (opt('--action') || '').trim();
      const msgs = { start: 'SSH 服务已启动', stop: 'SSH 服务已停止', restart: 'SSH 服务已重启', enable: 'SSH 已设为开机自启', disable: 'SSH 已取消开机自启' };
      if (!Object.prototype.hasOwnProperty.call(msgs, action)) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: 'action 仅支持 start/stop/restart/enable/disable' } });
      }
      const out = sshMutate((st) => {
        if (!st.supported) return null;
        if (action === 'start' || action === 'restart') st.active = true;
        if (action === 'stop') st.active = false;
        if (action === 'enable') st.enabled = true;
        if (action === 'disable') st.enabled = false;
        return { ok: true, status: sshStatus(st), message: msgs[action] };
      });
      if (!out) return emit(1, { ok: false, error: { code: 'ssh_unsupported', message: '未安装 openssh-server（未找到 sshd）' } });
      return emit(0, out);
    }

    case 'ssh-root-password': {
      const pw = b64(opt('--password-b64'));
      if (pw.length < 8 || pw.length > 128 || /[\x00-\x1f\x7f]/.test(pw)) {
        return emit(1, { ok: false, error: { code: 'invalid_argument', message: 'root 密码需为 8–128 位且不含控制字符' } });
      }
      const out = sshMutate((st) => {
        st.root_password_set = true;
        return { ok: true, status: sshStatus(st), message: 'root 密码已更新（用于 SSH 密码登录与串口登录）' };
      });
      return emit(0, out);
    }

    case 'share-status': {
      const st = loadSharesState();
      return emit(0, { ok: true, status: sharesStatus(st) });
    }

    case 'share-init': {
      const out = sharesMutate((st) => ({ ok: true, status: sharesStatus(st), message: '共享基础配置已初始化' }));
      return emit(0, out);
    }

    case 'share-settings-set': {
      const sambaRaw = opt('--samba-enabled');
      const webdavRaw = opt('--webdav-enabled');
      const port = Number(opt('--webdav-port'));
      if (sambaRaw == null || webdavRaw == null || opt('--webdav-port') == null) {
        return shareFail('missing_argument', '缺少 --samba-enabled/--webdav-enabled/--webdav-port');
      }
      if (!['true', 'false'].includes(sambaRaw) || !['true', 'false'].includes(webdavRaw)) {
        return shareFail('invalid_argument', '布尔参数仅支持 true/false');
      }
      if (!Number.isInteger(port) || port < 1 || port > 65535 || [22, 53, 67, 68, 80, 137, 138, 139, 443, 445, 1883, 1900, 5353, 8090].includes(port)) {
        return shareFail('invalid_argument', 'WebDAV 端口非法或与系统服务冲突');
      }
      if (port === 9999) return shareFail('invalid_argument', 'WebDAV 端口不可用（fake）');
      const sambaEnabled = sambaRaw === 'true';
      const webdavEnabled = webdavRaw === 'true';
      const stBefore = loadSharesState();
      if (sambaEnabled && !stBefore.samba_supported) return shareFail('share_samba_unsupported', '系统未安装 Samba（缺少 smbd/smbpasswd/pdbedit/testparm）');
      if (webdavEnabled && !stBefore.webdav_supported) return shareFail('share_webdav_unsupported', '未找到 WebDAV 服务程序（/opt/firerouter/panel/firerouter-webdav）');
      const out = sharesMutate((st) => {
        st.samba_enabled = sambaEnabled;
        st.webdav_enabled = webdavEnabled;
        st.webdav_port = port;
        return { ok: true, status: sharesStatus(st), message: '协议设置已保存并生效' };
      });
      return emit(0, out);
    }

    case 'share-user-set': {
      const username = opt('--username');
      const createRaw = opt('--create');
      const pwB64 = opt('--password-b64');
      if (!username) return shareFail('missing_argument', '缺少参数 --username');
      if (createRaw == null) return shareFail('missing_argument', '缺少参数 --create');
      if (!['true', 'false'].includes(createRaw)) return shareFail('invalid_argument', '--create 仅支持 true/false');
      const create = createRaw === 'true';
      let password = null;
      if (pwB64 != null) {
        if (pwB64 === '') return emit(1, { ok: false, error: { code: 'invalid_argument', message: '密码编码非法' } });
        try { password = Buffer.from(pwB64, 'base64').toString('utf8'); } catch (_) { return shareFail('invalid_argument', '密码编码非法'); }
      }
      const stBefore = loadSharesState();
      const idx = stBefore.users.findIndex((u) => u.username === username);
      if (create) {
        if (idx >= 0) return shareFail('share_user_exists', `共享用户 ${username} 已存在`);
        if (password == null) return shareFail('invalid_argument', '新建共享用户必须设置密码（至少 8 位）');
        if (username === 'conflictuser') return shareFail('share_user_conflict', `系统已存在同名账户 "${username}"，不能作为共享用户；请更换用户名`);
      } else if (idx < 0) {
        return shareFail('share_user_not_found', `共享用户 ${username} 不存在`);
      }
      if (password != null && (password.length < 8 || password.length > 128)) {
        return shareFail('invalid_argument', '密码长度需为 8–128 位');
      }
      if (username === 'failapply') return shareFail('share_apply_failed', '应用共享配置失败：fake apply failure');
      const out = sharesMutate((st) => {
        if (create) st.users.push({ username, password_set: true });
        else if (password != null) st.users[idx].password_set = true;
        const msg = create ? '共享用户已创建，Samba 与 WebDAV 共用该账号密码' : '共享用户密码已更新（Samba 与 WebDAV 同时生效）';
        return { ok: true, status: sharesStatus(st), message: msg };
      });
      return emit(0, out);
    }

    case 'share-user-delete': {
      const username = opt('--username');
      if (!username) return shareFail('missing_argument', '缺少参数 --username');
      const stBefore = loadSharesState();
      if (!stBefore.users.some((u) => u.username === username)) return shareFail('share_user_not_found', `共享用户 ${username} 不存在`);
      const out = sharesMutate((st) => {
        st.users = st.users.filter((u) => u.username !== username);
        st.shares = st.shares.map((s) => {
          const acl = { ...(s.acl || {}) };
          delete acl[username];
          return { ...s, acl };
        });
        return { ok: true, status: sharesStatus(st), message: '共享用户已删除，并已从所有共享权限中移除' };
      });
      return emit(0, out);
    }

    case 'share-set': {
      const id = opt('--id');
      const name = (opt('--name') || '').trim().toLowerCase();
      const spath = opt('--path');
      const comment = b64(opt('--comment-b64'));
      let acl;
      try { acl = JSON.parse(b64(opt('--acl-b64')) || '{}'); } catch (_) { return shareFail('invalid_argument', '共享权限 JSON 非法'); }
      if (id == null) return shareFail('missing_argument', '缺少参数 --id（新建请传空字符串）');
      if (!name) return shareFail('invalid_argument', '共享名称不能为空');
      if (!spath || !spath.startsWith('/') || spath.includes('..')) return shareFail('invalid_argument', '共享目录路径需为绝对路径且不能包含 ..');
      if (spath.startsWith('/etc') || spath.startsWith('/usr') || spath.startsWith('/var/lib/firerouter/panel')) {
        return shareFail('invalid_argument', '共享目录路径不允许使用系统目录');
      }
      if (spath.startsWith('/srv/fail-apply')) return shareFail('share_apply_failed', '应用共享配置失败：fake apply failure');
      const stBefore = loadSharesState();
      const known = new Set(stBefore.users.map((u) => u.username));
      const normAcl = {};
      for (const [u, a] of Object.entries(acl || {})) {
        if (!known.has(u)) return shareFail('invalid_argument', `共享权限引用了不存在的用户：${u}`);
        if (a !== 'ro' && a !== 'rw') return shareFail('invalid_argument', '权限只能为 ro（只读）或 rw（读写）');
        normAcl[u] = a;
      }
      if (!Object.keys(normAcl).length) return shareFail('invalid_argument', '请至少为一个共享用户分配只读或读写权限');
      if (id === '') {
        if (stBefore.shares.some((s) => s.name === name)) return shareFail('share_name_exists', `共享名称 ${name} 已存在`);
      } else if (!stBefore.shares.some((s) => s.id === id)) {
        return shareFail('share_not_found', '共享不存在或已被删除');
      }
      if (stBefore.shares.some((s) => s.name === name && s.id !== id)) return shareFail('share_name_exists', `共享名称 ${name} 已被其他共享使用`);
      const out = sharesMutate((st) => {
        if (id === '') {
          const newId = crypto.randomBytes(4).toString('hex');
          st.shares.push({ id: newId, name, path: spath, comment, acl: normAcl });
          return { ok: true, status: sharesStatus(st), message: '共享已创建，已同时发布到 Samba 与 WebDAV' };
        }
        const sh = st.shares.find((s) => s.id === id);
        sh.name = name; sh.path = spath; sh.comment = comment; sh.acl = normAcl;
        return { ok: true, status: sharesStatus(st), message: '共享已更新，Samba 与 WebDAV 配置已同步' };
      });
      return emit(0, out);
    }

    case 'share-delete': {
      const id = opt('--id');
      if (!id) return shareFail('missing_argument', '缺少参数 --id');
      if (!loadSharesState().shares.some((s) => s.id === id)) return shareFail('share_not_found', '共享不存在或已被删除');
      const out = sharesMutate((st) => {
        st.shares = st.shares.filter((s) => s.id !== id);
        return { ok: true, status: sharesStatus(st), message: '共享已删除，已从 Samba 与 WebDAV 下架（目录文件保留）' };
      });
      return emit(0, out);
    }

    case 'proxy-status':
      return emit(0, {
        ok: true,
        status: { running: false, core: '', core_path: '', pid: 0, last_error: '' },
      });

    case 'proxy-start':
      return emit(0, {
        ok: true,
        status: { running: true, core: 'sing-box', core_path: '/usr/local/bin/sing-box', pid: 12345 },
      });

    case 'proxy-stop':
      return emit(0, { ok: true });

    default:
      return emit(1, {
        ok: false,
        error: { code: 'unknown_command', message: `fake helper: unknown command ${cmd}` },
      });
  }
}

main();
