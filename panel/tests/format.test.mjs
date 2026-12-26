// 回归测试：系统状态页的内存/磁盘字节换算（此前多除了 1024，把 KB 标成 MB、MB 标成 GB）。
// 运行：node --test tests/format.test.mjs
import test from 'node:test'
import assert from 'node:assert/strict'
import { fmtBytes, sizeUnit } from '../web/src/utils/format.js'

test('字节换算：1024 进制与单位选择', () => {
  assert.equal(fmtBytes(0), '0 B')
  assert.equal(fmtBytes(1500), '1.5 KB')
  assert.equal(fmtBytes(100 * 1024 * 1024), '100.0 MB')
  assert.equal(fmtBytes(5 * 1024 ** 3), '5.0 GB')
  assert.equal(fmtBytes(2 * 1024 ** 4), '2.0 TB')
  assert.equal(fmtBytes(null), '—')
})

test('CC-A80 板端实测值：2GB 内存 / 7GB eMMC 不再被放大 1024 倍', () => {
  // 板端 /api/system/status 实测：total=2104971264 B（2007 MiB），available≈1906802688 B（1.78 GiB）
  const memTotal = 2104971264
  const memAvail = 1906802688
  assert.equal(sizeUnit(memTotal), 3) // GB
  assert.equal(fmtBytes(memTotal, sizeUnit(memTotal)), '2.0 GB')
  assert.equal(fmtBytes(memAvail, sizeUnit(memTotal)), '1.8 GB')
  // 旧实现: Math.round(2104971264/1024)+' MB' => '2055636 MB'（错误）
  assert.notEqual(fmtBytes(memTotal), '2055636 MB')

  // 磁盘：total=7505735680 B（6.99 GiB），available≈5966323712 B（5.56 GiB）
  const diskTotal = 7505735680
  const diskAvail = 5966323712
  assert.equal(fmtBytes(diskTotal, sizeUnit(diskTotal)), '7.0 GB')
  assert.equal(fmtBytes(diskAvail, sizeUnit(diskTotal)), '5.6 GB')
})