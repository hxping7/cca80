'use strict';
/*
 * Fake root helper for CC-A80 panel integration tests.
 *
 * Invoked through CCA80_HELPER_PREFIX as:
 *   <node> <this-script> <helper-command> [args...]
 *
 * Every invocation is appended as a JSON line to the file in
 * env CCA80_TEST_HELPER_LOG so the test suite can assert that the panel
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

  const logPath = process.env.CCA80_TEST_HELPER_LOG;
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

  // ---- fake SSH state (persisted to CCA80_FAKE_SSH_STATE when set) ----
  const sshPath = process.env.CCA80_FAKE_SSH_STATE || '';
  const sshHostFp = 'SHA256:' + crypto.createHash('sha256').update('cca80-fake-host-key').digest('base64').replace(/=+$/, '');
  const sshDefaults = () => ({
    supported: process.env.CCA80_FAKE_SSH_SUPPORTED !== '0',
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
      config_file: '/etc/ssh/sshd_config.d/10-cca80-panel.conf',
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

  switch (cmd) {
    case 'wifi-scan':
      return emit(0, {
        ok: true,
        networks: [
          { ssid: 'PHICOMM_9F', bssid: 'aa:bb:cc:dd:ee:01', signal: -42, channel: 6, freq_mhz: 2437, security: 'wpa2', connected: true },
          { ssid: 'Guest-2.4', bssid: 'aa:bb:cc:dd:ee:02', signal: -65, channel: 11, freq_mhz: 2462, security: 'wpa2', connected: false },
        ],
      });

    case 'wifi-status':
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
        },
      });

    case 'setup-status':
      return emit(0, {
        ok: true,
        wifi_configured: process.env.CCA80_FAKE_WIFI_CONFIGURED !== '0',
        wifi_connected: process.env.CCA80_FAKE_WIFI_CONNECTED !== '0',
        ssid: process.env.CCA80_FAKE_WIFI_CONFIGURED === '0' ? '' : 'PHICOMM_9F',
        management_cidr: '192.168.1.253/24',
        management_ip: '192.168.1.253',
        setup_dhcp_active: process.env.CCA80_FAKE_WIFI_CONFIGURED === '0',
        relayd_active: process.env.CCA80_FAKE_WIFI_CONFIGURED !== '0',
      });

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
      return emit(0, { ok: true, ...pending() });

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

    case 'net-confirm':
      return emit(0, { ok: true });

    case 'net-rollback':
      return emit(0, { ok: true, skipped: true });

    case 'ota-status': {
      const supported = process.env.CCA80_FAKE_OTA_SUPPORTED !== '0';
      return emit(0, {
        ok: true,
        supported,
        pending_armed: process.env.CCA80_FAKE_OTA_ARMED === '1',
        free_bytes: Number(process.env.CCA80_FAKE_OTA_FREE_BYTES || String(5 * 1024 * 1024 * 1024)),
        disk_bytes: Number(process.env.CCA80_FAKE_OTA_DISK_BYTES || '7818182656'),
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
