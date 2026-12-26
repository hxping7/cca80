// 系统资源字节数格式化。后端 /api/system/status 的 memory/disk/swap 字段单位都是字节（B）。

const SIZE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB']

// 按 1024 进制选出合适的单位下标（0=B, 1=KB, 2=MB, 3=GB, 4=TB）。
export function sizeUnit(bytes) {
  let n = Math.abs(Number(bytes) || 0)
  let i = 0
  while (n >= 1024 && i < SIZE_UNITS.length - 1) {
    n /= 1024
    i++
  }
  return i
}

// 把字节数格式化成带单位的字符串。
// 传 unit（sizeUnit 的返回值）时固定用该单位，适合“可用 / 总量”按同一单位对比。
export function fmtBytes(bytes, unit) {
  if (bytes == null || !isFinite(bytes)) return '—'
  const i = unit == null ? sizeUnit(bytes) : unit
  const n = Number(bytes) / Math.pow(1024, i)
  return (i === 0 ? Math.round(n) : n.toFixed(1)) + ' ' + SIZE_UNITS[i]
}