<template>
  <div class="setup-page" data-setup-page>
    <div class="page-head">
      <div>
        <h1>初始化向导</h1>
        <div class="sub">首次使用只需三步：设置管理员密码（可跳过）、连接网络、完成并进入面板。</div>
      </div>
      <div class="btn-row">
        <button class="btn" @click="loadAll()" :disabled="loading">
          <span v-if="loading" class="spinner"></span> 刷新状态
        </button>
      </div>
    </div>

    <div v-if="error" class="alert err"><div class="alert-title">加载失败</div>{{ error }}</div>

    <!-- 网络配置两阶段确认横幅 -->
    <div v-if="pending" class="alert warn" data-setup-pending>
      <div class="alert-title">
        ⚠ {{ pendingLabel }}配置待确认<template v-if="pendingTarget">：{{ pendingTarget }}</template> · 剩余 {{ remainText }}
      </div>
      <div v-if="pending.action === 'mgmt'">
        管理 IP 已切换到 <b class="mono">{{ pendingTarget || mgmtCidr }}</b>。请在倒计时内从<b>新地址</b>访问并登录面板，再点击「确认保持」；
        超时（180 秒）将自动回滚到原管理 IP。
      </div>
      <div v-else-if="pending.action === 'wifi'">
        WiFi 已连接并通过校验，但尚未确认。请点击「确认保持」；若超时（120 秒）未确认，系统会自动回滚到原配置。
      </div>
      <div v-else-if="pending.action === 'mode'">
        有线网口 + WiFi AP 模式已应用并通过校验：请确认当前管理地址
        <b class="mono">{{ mgmtIp || mgmtCidr || '—' }}</b> 可访问（网口直连或连接新 AP），再点击「确认保持」；
        超时（180 秒）未确认将自动回滚到原网络模式。
      </div>
      <div v-else>
        网络配置已应用但尚未确认。请在倒计时内确认当前管理链路仍可访问后点击「确认保持」，否则超时自动回滚。
      </div>
      <div class="btn-row" style="margin-top:10px">
        <button class="btn btn-primary" data-setup-confirm @click="doConfirm" :disabled="busy">确认保持</button>
        <button class="btn btn-danger" data-setup-rollback @click="doRollback" :disabled="busy">立即回滚</button>
      </div>
    </div>

    <!-- 步骤指示 -->
    <div class="setup-steps" role="list">
      <button type="button" class="setup-step" :class="{ active: step === 1, done: step > 1 }" data-setup-step-tab="1" @click="goStep(1)">
        <span class="setup-step-num">{{ step > 1 ? '✓' : '1' }}</span>
        <span class="setup-step-text"><b>管理员密码</b><small>可跳过，保持默认密码</small></span>
      </button>
      <span class="setup-step-line" :class="{ done: step > 1 }"></span>
      <button type="button" class="setup-step" :class="{ active: step === 2, done: step > 2 }" data-setup-step-tab="2" @click="goStep(2)">
        <span class="setup-step-num">{{ step > 2 ? '✓' : '2' }}</span>
        <span class="setup-step-text">
          <b>连接网络</b>
          <small>{{ step2Subtitle }}</small>
        </span>
      </button>
      <span class="setup-step-line" :class="{ done: step > 2 }"></span>
      <button type="button" class="setup-step" :class="{ active: step === 3, done: canFinishWifi && step === 3 }" data-setup-step-tab="3" @click="goStep(3)">
        <span class="setup-step-num">3</span>
        <span class="setup-step-text"><b>完成</b><small>确认并进入面板</small></span>
      </button>
    </div>

    <div v-if="loading && !setup" class="loading"><span class="spinner"></span> 正在读取初始化状态…</div>

    <!-- 步骤 1：管理员密码 -->
    <section v-if="step === 1" class="card" data-setup-step="password">
      <div class="card-title">设置管理员密码</div>
      <div class="alert info">
        当前账号为 <b>admin</b>，默认密码为 <b class="mono">firerouter-admin</b>。可以直接跳过保持默认密码，也可以在这里立即修改。
      </div>
      <form @submit.prevent="savePassword" style="max-width:560px">
        <div class="form-group">
          <label>当前密码</label>
          <input v-model="pwd.old" data-setup-pwd-old type="password" autocomplete="current-password" placeholder="默认 firerouter-admin" required />
        </div>
        <div class="form-row">
          <div class="form-group">
            <label>新密码（≥ 6 位）</label>
            <input v-model="pwd.next" data-setup-pwd-new type="password" autocomplete="new-password" minlength="6" required />
          </div>
          <div class="form-group">
            <label>确认新密码</label>
            <input v-model="pwd.confirm" data-setup-pwd-confirm type="password" autocomplete="new-password" minlength="6" required />
          </div>
        </div>
        <div class="btn-row" style="margin-top:8px">
          <button class="btn btn-primary" data-setup-pwd-save type="submit" :disabled="busy">保存新密码并继续</button>
          <button class="btn" data-setup-pwd-skip type="button" @click="goStep(2)" :disabled="busy">跳过，稍后修改</button>
        </div>
      </form>
    </section>

    <!-- 步骤 2：连接网络 -->
    <template v-if="step === 2">
      <div data-setup-step="wifi">
        <!-- 网络模式选择 -->
        <div class="card" data-setup-mode-card style="margin-bottom:16px">
          <div class="card-title">
            连接网络 · 选择工作模式
            <span class="badge" :class="currentMode === 'wired_ap' ? 'info' : (currentModeReady ? 'ok' : 'warn')">
              当前：{{ currentModeLabel }}
            </span>
          </div>
          <div class="hint" style="margin-bottom:12px">
            先确定本机的上行方式与无线角色。模式切换采用两阶段确认（先校验，再在 180 秒内点击「确认保持」，否则自动回滚）。
            <template v-if="modeDirty"> 当前已选中「{{ selectedModeLabel }}」，请点击下方对应表单的「应用」按钮完成切换。</template>
          </div>
          <div class="mode-grid">
            <button
              type="button"
              class="mode-card"
              :class="{ active: selectedMode === 'wifi_sta_relayd', disabled: !wifiSupported }"
              data-setup-mode="wifi_sta_relayd"
              :disabled="!wifiSupported || busy || connecting || !!pending"
              @click="selectMode('wifi_sta_relayd')"
            >
              <div class="mode-head">
                <b>WiFi 上行（STA + relayd）</b>
                <span class="badge" :class="selectedMode === 'wifi_sta_relayd' ? 'info' : 'muted'">{{ selectedMode === 'wifi_sta_relayd' ? '已选中' : '可选' }}</span>
              </div>
              <div class="mode-desc">
                wlan0 作为 STA 连接上级 WiFi；因当前 WiFi 芯片不支持 4 地址，网口侧通过 relayd 伪桥共享上行（3 地址 + 源 MAC 改写）。
              </div>
            </button>

            <button
              type="button"
              class="mode-card"
              :class="{ active: selectedMode === 'wired_ap', disabled: !apSupported }"
              data-setup-mode="wired_ap"
              :disabled="!apSupported || busy || connecting || !!pending"
              @click="selectMode('wired_ap')"
            >
              <div class="mode-head">
                <b>有线网口上行 + WiFi AP</b>
                <span class="badge" :class="selectedMode === 'wired_ap' ? 'info' : 'muted'">
                  {{ apSupported ? (selectedMode === 'wired_ap' ? '已选中' : '可选') : '硬件不支持' }}
                </span>
              </div>
              <div class="mode-desc">
                eth0（{{ ethernetPorts.join(' / ') || '未检测到网口' }}）接入上级路由器，wlan0 作为 AP 提供 WiFi 给下游手机/电脑；桥接 br0，与上游同一二层网络，由上游路由器分配地址。
              </div>
            </button>

            <div class="mode-card off" data-setup-mode-info="apsta">
              <div class="mode-head">
                <b>WiFi STA + AP 同时（AP+STA）</b>
                <span class="badge" :class="apStaSupported ? 'muted' : 'warn'">{{ apStaSupported ? '暂未实现' : '当前硬件不支持' }}</span>
              </div>
              <div class="mode-desc">
                {{ apStaNote || '同一无线模块同时作为 STA 连接上游 WiFi 并作为 AP 提供下游 SSID。' }}
                <template v-if="apStaSupported"> 该设备的无线模块声明支持并发，但本版本尚未提供并发模式配置。</template>
              </div>
            </div>

            <div class="mode-card off" data-setup-mode-info="router">
              <div class="mode-head">
                <b>路由模式（多网口 WAN/LAN 分流）</b>
                <span class="badge" :class="ethernetPorts.length >= 2 ? 'muted' : 'warn'">
                  {{ ethernetPorts.length >= 2 ? '暂未实现' : '当前设备不适用' }}
                </span>
              </div>
              <div class="mode-desc">
                {{ routerNote || '多网口设备可选择一个网口作为 WAN 上行、其余网口作为 LAN 并提供独立网段与路由。' }}
                <template v-if="ethernetPorts.length >= 2"> 当前构建尚未实现多网口路由模式。</template>
              </div>
            </div>
          </div>
        </div>

        <!-- 管理地址与 DHCP（对所有 profile 可用；修改管理 IP 为两阶段待确认） -->
        <div class="card" data-setup-network-card style="margin-bottom:16px">
          <div class="card-title">
            管理地址与 DHCP
            <span class="badge muted">{{ profileLabel }}</span>
          </div>
          <div class="hint" style="margin-bottom:12px">
            管理接口：<b class="mono">{{ mgmtInterface }}</b>；当前管理地址：
            <b class="mono">{{ mgmtCidr || mgmtIp || '—' }}</b>。
            可改为静态 IP（如 <span class="mono">192.168.10.253/24</span> 或裸 IPv4 <span class="mono">192.168.10.253</span>）；
            修改后进入 180 秒待确认，需从新地址访问并点击「确认保持」，否则自动回滚。
          </div>
          <div class="form-row">
            <div class="form-group" style="max-width:360px">
              <label>管理 IP（CIDR 或裸 IPv4）</label>
              <input v-model="netForm.mgmt" data-setup-mgmt-input placeholder="192.168.1.253/24" autocomplete="off" />
            </div>
          </div>
          <div class="btn-row" style="margin-top:8px">
            <button class="btn btn-primary" data-setup-mgmt-save @click="saveMgmt" :disabled="busy || netBusy || !!pending">
              {{ netBusy === 'mgmt' ? '提交中…' : '保存管理 IP（待确认）' }}
            </button>
            <span class="hint">当前：<span class="mono">{{ mgmtCidr || '—' }}</span></span>
          </div>

          <hr style="border:0;border-top:1px solid var(--border);margin:16px 0" />

          <div class="form-row">
            <div class="form-group" style="max-width:220px">
              <label>管理面 DHCP 服务</label>
              <label class="inline-check" style="margin-top:8px">
                <input type="checkbox" v-model="netForm.dhcpEnabled" data-setup-dhcp-enabled /> 启用 DHCP 服务器
              </label>
            </div>
            <div class="form-group">
              <label>地址池起始</label>
              <input v-model="netForm.dhcpStart" data-setup-dhcp-start placeholder="192.168.1.200" autocomplete="off" />
            </div>
            <div class="form-group">
              <label>地址池结束</label>
              <input v-model="netForm.dhcpEnd" data-setup-dhcp-end placeholder="192.168.1.240" autocomplete="off" />
            </div>
          </div>
          <div class="btn-row" style="margin-top:8px">
            <button class="btn btn-primary" data-setup-dhcp-save @click="saveDHCP" :disabled="busy || netBusy || !!pending">
              {{ netBusy === 'dhcp' ? '保存中…' : '保存 DHCP 设置' }}
            </button>
            <span class="hint">
              状态：
              <span class="badge" :class="dhcpActive ? 'ok' : 'muted'">{{ dhcpActive ? '运行中' : '已停止' }}</span>
              <template v-if="dhcpServer.auto">（自动模式：向导完成、WiFi 配置完成或 AP 模式下自动停止，之后可由上游 DHCP 接管；可随时在此显式开启/关闭）</template>
              <template v-else>（显式模式：已关闭时不会自动启动；开启后保持常驻，不受 WiFi/向导状态影响）</template>
            </span>
          </div>
          <div v-if="selectedMode === 'wired_ap' || currentMode === 'wired_ap'" class="alert warn" style="margin-top:10px">
            有线 AP 模式与上级路由器处于同一二层网络（br0），建议保持 DHCP <b>关闭</b>（自动模式在 AP 模式下也会自动停用）；
            若在此显式开启常驻 DHCP，可能与上游路由器 DHCP 冲突，仅在作为独立无上游 DHCP 的 AP 时使用。
          </div>
          <div class="hint" style="margin-top:8px">
            DHCP 网关自动使用管理地址（{{ mgmtIp || '—' }}）；地址池必须与管理地址同网段且不能包含网关。
          </div>
        </div>

        <!-- 模式 A：WiFi STA 上行 + relayd -->
        <template v-if="selectedMode === 'wifi_sta_relayd'">
          <div v-if="!wifiSupported" class="alert info">
            当前设备 profile（{{ profileLabel }}）未启用 WiFi，无需配置无线网络；请确认上方管理地址与 DHCP 后继续完成向导。
          </div>
          <template v-else>
            <div v-if="currentMode === 'wired_ap'" class="alert warn" style="margin-bottom:14px">
              当前设备运行在「有线网口上行 + WiFi AP」模式。提交下面的 WiFi STA 配置后，将自动关闭 AP 并切换为 WiFi STA + relayd 模式；
              若你正通过当前 AP 访问面板，连接会断开，请在 120 秒内通过新 WiFi 连接后的管理地址重新访问并点击「确认保持」，否则自动回滚到 AP 模式。
            </div>
            <div class="grid-2">
              <div class="card">
                <div class="card-title">
                  WiFi 上行状态（{{ wifiInterface }}）
                  <span class="badge" :class="wifiConnected ? 'ok' : (wifiConfigured ? 'warn' : 'muted')">
                    {{ wifiConnected ? '已连接' : (wifiConfigured ? '已配置但未连接' : '未配置') }}
                  </span>
                </div>
                <dl class="kv">
                  <dt>当前 SSID</dt><dd>{{ currentSsid || '—' }}</dd>
                  <dt>{{ wifiInterface }} IP 地址</dt><dd class="mono">{{ currentWifiIp || '—' }}</dd>
                  <dt>管理地址</dt><dd class="mono">{{ mgmtCidr || mgmtIp || '—' }}</dd>
                  <dt>网口 DHCP</dt>
                  <dd>
                    <span class="badge" :class="setup && setup.setup_dhcp_active ? 'info' : 'muted'">
                      {{ setup && setup.setup_dhcp_active ? '运行中' : '已关闭' }}
                      <template v-if="dhcpRangeText">（{{ dhcpRangeText }}）</template>
                    </span>
                  </dd>
                  <dt v-if="relaydCapable">relayd 业务转发</dt>
                  <dd v-if="relaydCapable">
                    <span class="badge" :class="setup && setup.relayd_active ? 'ok' : 'muted'">
                      {{ setup && setup.relayd_active ? '运行中' : '未运行' }}
                    </span>
                  </dd>
                </dl>
                <div v-if="wifiStaRequired && !wifiConfigured" class="hint" style="margin-top:12px">
                  当前处于首启向导模式：电脑接网口（{{ bridgeInterface }} 对应 LAN）可自动获得
                  <span class="mono">{{ dhcpRangeText || '首启 DHCP 地址池' }}</span> 的临时地址，
                  直接打开 <span class="mono">http://{{ mgmtIp || '192.168.1.253' }}/</span> 即可完成配置。
                  <template v-if="relaydCapable">配置并确认 WiFi 后，网口客户端将由上游路由器经 relayd 下发地址（不使用 4 地址透明桥）。</template>
                </div>
                <div v-else class="hint" style="margin-top:12px">
                  WiFi 已配置，可在此重新连接新的 WiFi；提交后仍需在倒计时内点击「确认保持」。
                </div>
              </div>

              <div class="card">
                <div class="card-title">
                  连接 WiFi（STA 上行）
                  <button class="btn btn-sm" @click="doScan" :disabled="scanning || busy" data-setup-scan>
                    {{ scanning ? '扫描中…' : '扫描周边 WiFi' }}
                  </button>
                </div>
                <form @submit.prevent="doConnect" data-setup-wifi-form>
                  <div class="form-group">
                    <label>SSID</label>
                    <input v-model="form.ssid" data-setup-ssid maxlength="32" placeholder="从扫描结果选择，或手动输入隐藏 WiFi" required />
                  </div>
                  <div class="form-group">
                    <label>密码（开放网络留空）</label>
                    <input v-model="form.password" data-setup-password type="password" autocomplete="off" placeholder="8–63 位" />
                  </div>
                  <div class="btn-row">
                    <label class="inline-check"><input type="checkbox" v-model="form.hidden" /> 隐藏网络</label>
                    <button class="btn btn-primary" data-setup-connect type="submit" :disabled="busy || connecting || !!pending">
                      {{ connecting ? '正在连接并验证…' : '连接并验证 WiFi' }}
                    </button>
                  </div>
                  <div v-if="connecting" class="hint">
                    正在应用 netplan、等待 {{ wifiInterface }} 获取地址<template v-if="relaydCapable">并启动 relayd</template>，约 10–30 秒，请保持当前页面打开…
                  </div>
                  <div v-else class="hint">
                    提交后会先尝试连接并校验；成功后出现上方待确认横幅，请在倒计时内点击「确认保持」，超时自动回滚。
                  </div>
                </form>

                <div v-if="scanList.length" class="table-wrap" style="margin-top:12px">
                  <table class="table">
                    <thead><tr><th>SSID</th><th>信号</th><th>加密</th><th></th></tr></thead>
                    <tbody>
                      <tr v-for="n in scanList" :key="n.bssid + n.ssid">
                        <td>{{ n.ssid || '(隐藏网络)' }}</td>
                        <td>{{ n.signal_dbm != null ? n.signal_dbm + ' dBm' : '—' }}</td>
                        <td>{{ n.security || '开放' }}</td>
                        <td>
                          <button class="btn btn-sm" type="button" @click="pickNetwork(n)" :disabled="busy || connecting || !!pending">选择</button>
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </div>
                <div v-else class="empty">点击「扫描周边 WiFi」列出可用网络</div>
              </div>
            </div>
          </template>
        </template>

        <!-- 模式 B：有线网口上行 + WiFi AP -->
        <template v-else-if="selectedMode === 'wired_ap'">
          <div v-if="!apSupported" class="alert warn">
            当前设备无线模块（{{ profileLabel }}）未声明支持 AP 模式，无法启用「有线网口上行 + WiFi AP」。
          </div>
          <template v-else>
            <div v-if="currentMode === 'wifi_sta_relayd'" class="alert warn" style="margin-bottom:14px">
              <b>切换提示：</b>应用 AP 模式后，wlan0 会停止当前 WiFi STA 上行并切换为 AP，relayd 停止，eth0 与 AP 桥接到 br0；
              <b>若你正通过本机 WiFi 管理面板，当前连接会立即断开</b>。请改用网线把电脑接到 eth0（{{ ethernetPorts.join(' / ') || 'eth0' }}）后访问
              <span class="mono">http://{{ mgmtIp || mgmtCidr || '192.168.1.253' }}/</span>，并在 180 秒内点击「确认保持」，否则自动回滚。
            </div>
            <div class="grid-2">
              <div class="card">
                <div class="card-title">
                  有线 AP 状态（{{ wifiInterface }}）
                  <span class="badge" :class="apActive ? 'ok' : (apConfigured ? 'warn' : 'muted')">
                    {{ apActive ? '运行中' : (apConfigured ? '已配置但未运行' : '未配置') }}
                  </span>
                </div>
                <dl class="kv">
                  <dt>AP SSID</dt><dd>{{ setup && setup.ap_ssid ? setup.ap_ssid : '—' }}</dd>
                  <dt>AP 信道 / 隐藏</dt><dd>{{ apChannel || '—' }}<template v-if="apHidden"> · 隐藏</template></dd>
                  <dt>上游有线网口</dt><dd class="mono">{{ ethernetPorts.join(', ') || '—' }}</dd>
                  <dt>桥接口 / 管理地址</dt><dd class="mono">{{ bridgeInterface }} · {{ mgmtCidr || mgmtIp || '—' }}</dd>
                  <dt>本地 DHCP</dt>
                  <dd>
                    <span class="badge" :class="setup && setup.setup_dhcp_active ? 'warn' : 'muted'">
                      {{ setup && setup.setup_dhcp_active ? '运行中（可能与上游冲突）' : '已关闭（由上游路由器分配）' }}
                    </span>
                  </dd>
                </dl>
                <div class="hint" style="margin-top:12px">
                  工作方式：eth0 接上级路由器 LAN 口；手机/电脑连接本机 AP 后，经 br0 桥接到上级路由器并直接从上级 DHCP 获取地址与上网网关。
                  管理地址仍绑定在 br0；若上游网段与本机静态管理地址不同，请在上方修改管理 IP，或通过 br0 从上游获取的地址访问（见「网络与 WiFi」页接口地址）。
                </div>
              </div>

              <div class="card">
                <div class="card-title">
                  WiFi AP 配置（{{ wifiInterface }}）
                  <span class="badge muted">hostapd · WPA2-PSK</span>
                </div>
                <form @submit.prevent="applyAPMode" data-setup-ap-form>
                  <div class="form-group">
                    <label>AP 名称（SSID，1–32 字节）</label>
                    <input v-model="apForm.ssid" data-setup-ap-ssid maxlength="32" placeholder="例如 FireRouter-AP" autocomplete="off" required />
                  </div>
                  <div class="form-row">
                    <div class="form-group">
                      <label>AP 密码（8–63 位）</label>
                      <input v-model="apForm.password" data-setup-ap-password type="password" autocomplete="new-password"
                        :placeholder="apPasswordSet ? '已设置，修改时请重新输入' : '至少 8 位'" />
                    </div>
                    <div class="form-group" style="max-width:140px">
                      <label>信道（1–{{ apChannelMax }}）</label>
                      <input v-model.number="apForm.channel" data-setup-ap-channel type="number" :min="1" :max="apChannelMax" />
                    </div>
                  </div>
                  <div class="btn-row">
                    <label class="inline-check"><input type="checkbox" v-model="apForm.hidden" /> 隐藏 SSID</label>
                    <button class="btn btn-primary" data-setup-ap-apply type="submit" :disabled="busy || connecting || !!pending">
                      {{ connecting ? '正在应用并校验 AP…' : (currentMode === 'wired_ap' ? '更新 AP 配置并验证' : '应用 AP 模式并验证') }}
                    </button>
                  </div>
                  <div v-if="connecting" class="hint">
                    正在停止 relayd、切换 netplan 并启动 hostapd；若当前通过 WiFi 管理本机，连接会断开，请改用 eth0 直连等待结果…
                  </div>
                  <div v-else class="hint">
                    提交后 hostapd 会以 wlan0 提供上述 SSID 并桥入 br0；校验通过后出现待确认横幅，请在 180 秒内点击「确认保持」，超时自动回滚。
                  </div>
                </form>
              </div>
            </div>
          </template>
        </template>
      </div>

      <div class="setup-foot btn-row">
        <button class="btn" @click="goStep(1)" :disabled="busy || connecting">上一步：管理员密码</button>
        <button class="btn btn-primary" data-setup-next @click="goStep(3)" :disabled="busy || connecting || !!pending || !canFinishWifi" :title="nextButtonTitle">
          下一步：完成
        </button>
        <button class="btn" data-setup-skip @click="skipWizard" :disabled="busy || connecting || !!pending">暂时跳过向导，直接进入面板</button>
      </div>
    </template>

    <!-- 步骤 3：完成 -->
    <section v-if="step === 3" class="card" data-setup-step="done">
      <div class="card-title">初始化完成</div>
      <div v-if="!canFinishWifi" class="alert warn">
        {{ incompleteHint }}
      </div>
      <dl class="kv">
        <dt>网络模式</dt>
        <dd>
          <span class="badge" :class="currentMode === 'wired_ap' ? 'info' : 'ok'">{{ currentModeLabel }}</span>
        </dd>
        <template v-if="currentMode === 'wired_ap'">
          <dt>WiFi AP</dt>
          <dd>
            {{ setup && setup.ap_ssid || '—' }}
            <span class="badge" :class="apActive ? 'ok' : 'warn'" style="margin-left:6px">{{ apActive ? '运行中' : '未运行' }}</span>
            <span class="hint"> 信道 {{ apChannel || '—' }}</span>
          </dd>
          <dt>上游网口</dt><dd class="mono">{{ ethernetPorts.join(', ') || '—' }}</dd>
        </template>
        <template v-else-if="wifiSupported">
          <dt>WiFi 配置</dt>
          <dd><span class="badge" :class="wifiConfigured ? 'ok' : (wifiStaRequired ? 'warn' : 'muted')">{{ wifiConfigured ? '已配置' : (wifiStaRequired ? '未配置' : '未使用（可选）') }}</span></dd>
          <template v-if="wifiConfigured">
            <dt>当前 SSID</dt><dd>{{ currentSsid || '—' }}</dd>
            <dt>{{ wifiInterface }} IP 地址</dt><dd class="mono">{{ currentWifiIp || '—' }}</dd>
          </template>
        </template>
        <dt>管理地址</dt><dd class="mono">{{ mgmtCidr || mgmtIp || '—' }}</dd>
        <dt>DHCP 服务</dt>
        <dd>
          <span class="badge" :class="setup && setup.setup_dhcp_active ? 'info' : 'muted'">
            {{ setup && setup.setup_dhcp_active ? '运行中' : '已关闭' }}
            <template v-if="dhcpRangeText">（{{ dhcpRangeText }}）</template>
          </span>
        </dd>
        <template v-if="relaydCapable && currentMode !== 'wired_ap'">
          <dt>relayd 业务转发</dt>
          <dd>
            <span class="badge" :class="setup && setup.relayd_active ? 'ok' : 'muted'">
              {{ setup && setup.relayd_active ? '运行中' : '未运行' }}
            </span>
          </dd>
        </template>
      </dl>
      <div class="alert info" style="margin-top:14px">
        完成向导后，面板管理地址保持 <span class="mono">{{ mgmtCidr || mgmtIp || '—' }}</span>。
        <template v-if="currentMode === 'wired_ap'">
          eth0（{{ ethernetPorts.join(', ') || 'eth0' }}）接上级路由器后，手机连接 AP「{{ setup && setup.ap_ssid || '—' }}」即可由上游路由器经 br0 直接分配地址上网。
        </template>
        <template v-else-if="relaydCapable">
          接在 LAN（桥接口 <span class="mono">{{ bridgeInterface }}</span>）的电脑将由上游路由器经 relayd 下发地址；
        </template>
        后续可在「网络与 WiFi」页修改管理 IP、DHCP 范围与开关、额外静态 IP，或重新配置 WiFi / 切换网络模式。
      </div>
      <div class="btn-row">
        <button class="btn btn-primary" data-setup-finish @click="finish" :disabled="busy || finishing || !canFinishWifi">
          {{ finishing ? '正在完成…' : '完成并进入面板' }}
        </button>
        <button class="btn" @click="goStep(2)" :disabled="busy || finishing">返回网络设置</button>
        <button class="btn" @click="loadAll()" :disabled="loading">重新检查状态</button>
        <button class="btn" data-setup-skip @click="skipWizard" :disabled="busy || finishing">暂时跳过向导</button>
      </div>
    </section>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted, onBeforeUnmount } from 'vue'
import { useRouter } from 'vue-router'
import { setupApi, networkApi } from '../api.js'
import { changePassword } from '../state/auth.js'
import { toast, errToast } from '../utils/toast.js'

const router = useRouter()

const loading = ref(false)
const error = ref('')
const setup = ref(null)
const overview = ref(null)
const wifi = ref(null)
const scanList = ref([])
const scanning = ref(false)
const busy = ref(false)
const connecting = ref(false)
const finishing = ref(false)
const netBusy = ref('')
const step = ref(1)
const stepTouched = ref(false)
const initialized = ref(false)
const now = ref(Date.now())
const selectedMode = ref('wifi_sta_relayd')
const modeTouched = ref(false)

const form = reactive({ ssid: '', password: '', hidden: false })
const apForm = reactive({ ssid: '', password: '', hidden: false, channel: 6 })
const pwd = reactive({ old: '', next: '', confirm: '' })
const netForm = reactive({ mgmt: '', dhcpEnabled: true, dhcpStart: '', dhcpEnd: '' })

let clockTimer = null
let pollTimer = null

const SWITCH_HINT = '管理地址切换中，若当前页面失去连接请稍后尝试原/新地址'

const pending = computed(() => (overview.value && overview.value.pending) || null)
const pendingTarget = computed(() => (pending.value && pending.value.target) || '')
const pendingLabel = computed(() => {
  const a = pending.value && pending.value.action
  if (a === 'wifi') return 'WiFi '
  if (a === 'mgmt') return '管理 IP '
  if (a === 'extra') return '额外静态 IP '
  if (a === 'mode') return '网络模式（AP）'
  return '网络'
})
const remainText = computed(() => {
  if (!pending.value || !pending.value.expires_at) return ''
  const ms = new Date(pending.value.expires_at).getTime() - now.value
  if (ms <= 0) return '即将超时'
  const s = Math.floor(ms / 1000)
  return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0')
})

const currentMode = computed(() => {
  const m = (setup.value && setup.value.network_mode) || (overview.value && overview.value.network_mode) || 'wifi_sta_relayd'
  return m === 'wired_ap' ? 'wired_ap' : 'wifi_sta_relayd'
})
const currentModeLabel = computed(() => (currentMode.value === 'wired_ap' ? '有线网口上行 + WiFi AP' : 'WiFi 上行 + relayd'))
const selectedModeLabel = computed(() => (selectedMode.value === 'wired_ap' ? '有线网口上行 + WiFi AP' : 'WiFi 上行 + relayd'))
const modeDirty = computed(() => selectedMode.value !== currentMode.value)

const wifiSupported = computed(() => {
  const st = setup.value || {}
  const ov = overview.value || {}
  if (ov.wifi_interface) return true
  if (st.wifi_ap_supported || st.wifi_configured) return true
  if (Array.isArray(st.supported_modes)) return st.supported_modes.includes('wifi_sta_relayd')
  return false
})
const apSupported = computed(() => !!(setup.value && setup.value.wifi_ap_supported))
const apStaSupported = computed(() => !!(setup.value && setup.value.ap_sta_supported))
const apStaNote = computed(() => (setup.value && setup.value.ap_sta_note) || '')
const ethernetPorts = computed(() => {
  const st = setup.value || {}
  const ov = overview.value || {}
  if (Array.isArray(st.ethernet_ports) && st.ethernet_ports.length) return st.ethernet_ports
  if (Array.isArray(ov.ethernet_ports)) return ov.ethernet_ports
  return []
})
const routerNote = computed(() => (setup.value && setup.value.router_mode_note) || '')

const wifiStaRequired = computed(() => {
  const st = setup.value || {}
  return st.wifi_required !== false && currentMode.value !== 'wired_ap'
})
const wifiConfigured = computed(() => !!(setup.value && setup.value.wifi_configured))
const wifiConnected = computed(() => !!(setup.value && setup.value.wifi_connected) || !!(wifi.value && wifi.value.connected))
const apConfigured = computed(() => !!(setup.value && setup.value.ap_configured))
const apActive = computed(() => !!(setup.value && setup.value.ap_active))
const apChannel = computed(() => Number((setup.value && setup.value.ap_channel) || 0) || 0)
const apHidden = computed(() => !!(setup.value && setup.value.ap_hidden))
const apPasswordSet = computed(() => !!(setup.value && setup.value.ap_password_set))
const apChannelMax = computed(() => Number((setup.value && setup.value.ap_channel_max) || 13) || 13)

const currentModeReady = computed(() => {
  const st = setup.value || {}
  if (currentMode.value === 'wired_ap') return !!(st.network_ready || (st.ap_configured && st.ap_active))
  if (st.wifi_required === false) return st.network_ready !== false
  return !!(st.wifi_configured && (st.wifi_connected || (wifi.value && wifi.value.connected)))
})
const canFinishWifi = computed(() => {
  if (pending.value) return false
  if (modeDirty.value) return false
  if (currentMode.value === 'wired_ap') return !!(setup.value && setup.value.network_ready) && apConfigured.value
  return currentModeReady.value
})
const incompleteHint = computed(() => {
  if (pending.value) return '请先确认或回滚当前待确认的网络变更。'
  if (modeDirty.value) return `已选中「${selectedModeLabel.value}」但尚未应用：请返回上一步点击对应的「应用」并完成待确认，或切回当前模式。`
  if (currentMode.value === 'wired_ap') return '尚未检测到已运行的 WiFi AP。请返回上一步完成 AP 配置并点击「确认保持」，或使用「暂时跳过向导」。'
  return '尚未检测到已连接的 WiFi。请返回上一步完成 WiFi 连接并点击「确认保持」，或使用「暂时跳过向导」。'
})

const relaydCapable = computed(() => {
  const st = setup.value || {}
  const ov = overview.value || {}
  return st.relayd_mode !== false && ov.relayd_mode !== false
})
const profileLabel = computed(() => (setup.value && setup.value.profile_display_name) || (overview.value && overview.value.profile_name) || (setup.value && setup.value.profile_id) || '未知设备')
const wifiInterface = computed(() => (overview.value && overview.value.wifi_interface) || (wifi.value && wifi.value.interface) || 'wlan0')
const mgmtInterface = computed(() => (setup.value && setup.value.management_interface) || (overview.value && overview.value.management_interface) || 'br0')
const bridgeInterface = computed(() => (overview.value && overview.value.bridge_interface) || mgmtInterface.value)
const currentSsid = computed(() => (setup.value && setup.value.ssid) || (wifi.value && wifi.value.ssid) || '')
const currentWifiIp = computed(() => (wifi.value && wifi.value.ip) || (setup.value && setup.value.wifi_ip) || '')
const mgmtIp = computed(() => (setup.value && setup.value.management_ip) || (overview.value && overview.value.management_ip) || '')
const mgmtCidr = computed(() => (setup.value && setup.value.management_cidr) || (overview.value && overview.value.management_cidr) || '')
const dhcpServer = computed(() => {
  const s = (setup.value && setup.value.dhcp_server) || (overview.value && overview.value.dhcp_server) || {}
  return Object.assign({ enabled: true, auto: true, active: false, start: '', end: '', gateway: '' }, s)
})
const dhcpActive = computed(() => !!(setup.value && setup.value.setup_dhcp_active) || !!dhcpServer.value.active)
const dhcpRangeText = computed(() => {
  const d = dhcpServer.value
  if (d.start && d.end) return d.start + ' – ' + d.end
  return ''
})
const step2Subtitle = computed(() => {
  if (currentMode.value === 'wired_ap') return '有线网口上行 + WiFi AP'
  return 'WiFi 上行（STA + relayd）或网口 + AP'
})
const nextButtonTitle = computed(() => {
  if (pending.value) return '请先确认或回滚当前待确认的网络变更'
  if (modeDirty.value) return `请先应用「${selectedModeLabel.value}」配置（或切回当前模式）`
  if (canFinishWifi.value) return '网络配置已就绪，可进入完成页'
  if (currentMode.value === 'wired_ap') return '请先完成 AP 配置并点击「确认保持」'
  return '请先完成 WiFi 连接并点击「确认保持」'
})

function selectMode(mode) {
  if (busy.value || connecting.value || pending.value) return
  if (mode === 'wired_ap' && !apSupported.value) return
  if (mode === 'wifi_sta_relayd' && !wifiSupported.value) return
  modeTouched.value = true
  selectedMode.value = mode
}

function syncNetworkInputs() {
  if (pending.value) return
  const cidr = mgmtCidr.value
  if (cidr) netForm.mgmt = cidr
  const d = dhcpServer.value
  netForm.dhcpEnabled = !!d.enabled
  if (d.start) netForm.dhcpStart = d.start
  if (d.end) netForm.dhcpEnd = d.end
  const st = setup.value || {}
  if (!apForm.ssid && st.ap_ssid) apForm.ssid = st.ap_ssid
  if (!apForm.channel) apForm.channel = Number(st.ap_channel_default || 6) || 6
  if (st.ap_hidden) apForm.hidden = true
}

async function loadAll(opts = {}) {
  const quiet = !!(opts && opts.quiet)
  if (!quiet) loading.value = true
  if (!quiet) error.value = ''
  try {
    const [st, ov] = await Promise.all([setupApi.status(), networkApi.overview()])
    if (st) setup.value = st
    if (ov) overview.value = ov
    if (!modeTouched.value && setup.value) {
      selectedMode.value = (setup.value.network_mode === 'wired_ap') ? 'wired_ap' : 'wifi_sta_relayd'
      if (!apSupported.value) selectedMode.value = 'wifi_sta_relayd'
    }
    syncNetworkInputs()
    // 首屏步骤只由 setup/overview 决定；不要等下方较慢的 wifiStatus 返回后再初始化，
    // 否则用户已点“跳过”进入第 2 步后，迟到的 wifiStatus 会把步骤重置回第 1 步。
    if (!initialized.value && setup.value) {
      initialized.value = true
      const p = (overview.value && overview.value.pending) || null
      // 若用户在状态返回前已经点了“跳过/下一步”，保留用户选择，不被迟到的初始化覆盖。
      if (!stepTouched.value) {
        const hasNet = setup.value.wifi_configured || setup.value.ap_configured || setup.value.network_mode === 'wired_ap'
        step.value = p ? 2 : (hasNet ? 2 : 1)
      }
    }
  } catch (e) {
    if (!quiet) error.value = e.message
  }
  if (wifiSupported.value) {
    try {
      wifi.value = await networkApi.wifiStatus()
    } catch (e) {
      if (!quiet && !error.value) error.value = e.message
    }
  }
  if (!quiet) loading.value = false
}

function goStep(n) {
  stepTouched.value = true
  if (n === 3 && !canFinishWifi.value) {
    toast(nextButtonTitle.value, 'warn')
    return
  }
  step.value = n
}

function isNetworkSwitchError(e) {
  return !e || e.status === 0 || e.code === 'network'
}

async function saveMgmt() {
  const cidr = netForm.mgmt.trim()
  if (!cidr) { toast('请输入管理 IP（CIDR 或裸 IPv4）', 'err'); return }
  netBusy.value = 'mgmt'
  try {
    const res = await networkApi.setMgmtIP(cidr)
    if (res && res.unchanged) {
      toast(res.message || '管理 IP 未变化', 'ok')
    } else {
      if (res && res.target) netForm.mgmt = res.target
      toast(res.message || '管理 IP 已应用，请在倒计时内从新地址访问并确认保持', 'ok', 7000)
    }
    await loadAll({ quiet: true })
  } catch (e) {
    if (isNetworkSwitchError(e)) {
      toast(SWITCH_HINT + '（若已提交成功，请从新地址访问并确认保持；否则等待自动回滚或回到原地址）', 'info', 9000)
    } else {
      errToast(e)
    }
  } finally { netBusy.value = '' }
}

async function saveDHCP() {
  netBusy.value = 'dhcp'
  try {
    const res = await networkApi.setDHCP({
      enabled: !!netForm.dhcpEnabled,
      start: netForm.dhcpStart.trim(),
      end: netForm.dhcpEnd.trim()
    })
    toast((res && res.message) || 'DHCP 设置已保存', 'ok')
    await loadAll({ quiet: true })
  } catch (e) {
    errToast(e)
  } finally { netBusy.value = '' }
}

async function doScan() {
  scanning.value = true
  try {
    const res = await networkApi.wifiScan()
    scanList.value = res.networks || []
  } catch (e) {
    errToast(e)
  } finally {
    scanning.value = false
  }
}

function pickNetwork(n) {
  form.ssid = n.ssid || ''
  form.password = ''
  form.hidden = false
}

async function doConnect() {
  const ssid = form.ssid.trim()
  if (!ssid) {
    toast('请输入或选择 WiFi SSID', 'err')
    return
  }
  if (form.password && (form.password.length < 8 || form.password.length > 63)) {
    toast('WiFi 密码长度需为 8–63 位（开放网络请留空）', 'err')
    return
  }
  connecting.value = true
  busy.value = true
  try {
    const payload = { ssid, hidden: !!form.hidden }
    if (form.password) payload.password = form.password
    const res = await networkApi.wifiConnect(payload)
    toast(res.message || 'WiFi 已应用并验证，请在倒计时内确认保持', 'ok', 4000)
    if (currentMode.value === 'wired_ap') {
      modeTouched.value = true
      selectedMode.value = 'wifi_sta_relayd'
    }
    await loadAll({ quiet: true })
  } catch (e) {
    errToast(e)
    await loadAll({ quiet: true })
  } finally {
    connecting.value = false
    busy.value = false
  }
}

async function applyAPMode() {
  const ssid = apForm.ssid.trim()
  if (!ssid) {
    toast('请输入 AP 名称（SSID）', 'err')
    return
  }
  if (apForm.password.length < 8 || apForm.password.length > 63) {
    toast('AP 密码长度需为 8–63 位', 'err')
    return
  }
  const ch = Number(apForm.channel)
  if (!Number.isInteger(ch) || ch < 1 || ch > apChannelMax.value) {
    toast(`AP 信道需在 1–${apChannelMax.value} 之间`, 'err')
    return
  }
  connecting.value = true
  busy.value = true
  try {
    const res = await networkApi.setMode({
      mode: 'wired_ap',
      ssid,
      password: apForm.password,
      hidden: !!apForm.hidden,
      channel: ch
    })
    apForm.password = ''
    modeTouched.value = true
    selectedMode.value = 'wired_ap'
    toast(res.message || 'AP 模式已应用并校验，请在倒计时内确认保持', 'ok', 5000)
    await loadAll({ quiet: true })
  } catch (e) {
    if (isNetworkSwitchError(e)) {
      toast('AP 模式切换中，若当前页面失联请改用网线接 eth0 后访问管理地址确认；超时 180 秒会自动回滚。', 'info', 9000)
    } else {
      errToast(e)
    }
    await loadAll({ quiet: true })
  } finally {
    connecting.value = false
    busy.value = false
  }
}

async function doConfirm() {
  if (!pending.value) return
  const action = pending.value.action
  const wasMgmt = action === 'mgmt'
  busy.value = true
  try {
    await networkApi.confirm(pending.value.id)
    const msg = action === 'wifi' ? 'WiFi 配置已保持'
      : (action === 'mode' ? 'AP 模式配置已保持' : (wasMgmt ? '管理 IP 配置已保持' : '网络配置已保持'))
    toast(msg, 'ok', wasMgmt ? 6000 : 3200)
  } catch (e) {
    if (wasMgmt && isNetworkSwitchError(e)) {
      toast(SWITCH_HINT, 'info', 7000)
    } else {
      errToast(e)
    }
    busy.value = false
    return
  }
  try {
    await loadAll({ quiet: wasMgmt })
  } finally {
    busy.value = false
  }
  if (canFinishWifi.value) step.value = 3
}

async function doRollback() {
  if (!pending.value) return
  const action = pending.value.action
  const wasMgmt = action === 'mgmt'
  busy.value = true
  try {
    await networkApi.rollback(pending.value.id)
    toast(wasMgmt ? '已请求回滚，地址切换中；若当前连接断开请稍后访问原管理地址' : '已回滚到原配置', 'ok', wasMgmt ? 6000 : 3200)
  } catch (e) {
    if (wasMgmt && isNetworkSwitchError(e)) {
      toast(SWITCH_HINT, 'info', 7000)
    } else {
      errToast(e)
    }
    busy.value = false
    return
  }
  try {
    await loadAll({ quiet: wasMgmt })
  } finally {
    busy.value = false
  }
}

async function savePassword() {
  if (!pwd.old || !pwd.next) {
    toast('请填写当前密码与新密码', 'err')
    return
  }
  if (pwd.next.length < 6) {
    toast('新密码长度不能少于 6 位', 'err')
    return
  }
  if (pwd.next !== pwd.confirm) {
    toast('两次输入的新密码不一致', 'err')
    return
  }
  busy.value = true
  try {
    await changePassword(pwd.old, pwd.next)
    toast('管理员密码已更新', 'ok')
    pwd.old = ''
    pwd.next = ''
    pwd.confirm = ''
    stepTouched.value = true
    step.value = 2
  } catch (e) {
    errToast(e)
  } finally {
    busy.value = false
  }
}

async function finish() {
  if (!canFinishWifi.value) {
    toast(incompleteHint.value, 'warn')
    return
  }
  finishing.value = true
  busy.value = true
  try {
    await setupApi.complete()
    toast('初始化完成，正在进入面板', 'ok')
    router.push('/')
  } catch (e) {
    errToast(e)
    finishing.value = false
    busy.value = false
  }
}

async function skipWizard() {
  if (pending.value) {
    toast('请先确认或回滚当前的网络配置', 'warn')
    return
  }
  busy.value = true
  try {
    await setupApi.complete()
    toast('已跳过初始化向导，可随时在「系统设置 → 初始化向导」重新打开', 'ok', 3600)
    router.push('/')
  } catch (e) {
    errToast(e)
    busy.value = false
  }
}

onMounted(() => {
  loadAll()
  clockTimer = setInterval(() => { now.value = Date.now() }, 1000)
  // 待确认期间每 3 秒静默刷新一次，倒计时超时自动回滚后页面自动恢复未配置状态。
  pollTimer = setInterval(() => {
    if (pending.value && !busy.value && !connecting.value) loadAll({ quiet: true })
  }, 3000)
})

onBeforeUnmount(() => {
  clearInterval(clockTimer)
  clearInterval(pollTimer)
})
</script>

<style scoped>
.setup-steps {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}
.setup-step {
  display: flex;
  align-items: center;
  gap: 10px;
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 10px 14px;
  color: var(--text-dim);
  cursor: pointer;
  flex: 1 1 190px;
  text-align: left;
  font-family: inherit;
  transition: border-color .15s, background .15s;
}
.setup-step:hover { border-color: #33466b; }
.setup-step.active { border-color: var(--accent-2); background: var(--card-2); color: var(--text); }
.setup-step.done .setup-step-num { background: var(--ok); color: #052e23; }
.setup-step-num {
  width: 30px;
  height: 30px;
  border-radius: 50%;
  background: var(--bg-2);
  border: 1px solid var(--border);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-weight: 700;
  color: var(--text);
  flex: 0 0 auto;
}
.setup-step.active .setup-step-num { background: var(--accent-2); border-color: var(--accent-2); color: #04211d; }
.setup-step-text { display: flex; flex-direction: column; min-width: 0; }
.setup-step-text b { font-size: 13.5px; color: var(--text); }
.setup-step-text small { font-size: 11.5px; color: var(--text-faint); margin-top: 1px; }
.setup-step-line { flex: 0 1 28px; height: 2px; background: var(--border); border-radius: 2px; }
.setup-step-line.done { background: var(--ok); }
.setup-foot {
  margin-top: 16px;
  padding: 12px 14px;
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.mode-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 10px;
}
.mode-card {
  display: flex;
  flex-direction: column;
  gap: 6px;
  text-align: left;
  background: var(--card-2);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 12px;
  color: var(--text);
  font-family: inherit;
  cursor: pointer;
  transition: border-color .15s, background .15s;
  min-width: 0;
}
.mode-card:hover:not(.disabled):not(.off) { border-color: #33466b; }
.mode-card.active { border-color: var(--accent-2); background: rgba(45, 212, 191, .08); }
.mode-card.off, .mode-card.disabled { cursor: default; opacity: .78; }
.mode-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}
.mode-head b { font-size: 13.5px; }
.mode-desc { font-size: 12px; line-height: 1.55; color: var(--text-dim); overflow-wrap: anywhere; }
@media (max-width: 700px) {
  .setup-steps { flex-direction: column; align-items: stretch; }
  .setup-step-line { display: none; }
  .setup-step { flex-basis: auto; width: 100%; }
  .setup-foot .btn { width: 100%; }
  .mode-grid { grid-template-columns: 1fr; }
}
</style>