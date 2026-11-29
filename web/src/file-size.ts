const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
const sizeFormat = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })

export function formatFileSize(bytes: number) {
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit++
  }
  return `${sizeFormat.format(value)} ${units[unit]}`
}
