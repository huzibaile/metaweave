// 当前标签页内设计工作台持有的编辑租约释放回调（DEF-034）。
// 退出登录时 AppShell 先调用 releaseActiveLease()，确保在令牌被清空前归还租约。

let activeRelease: (() => Promise<void>) | null = null

export function registerActiveLeaseRelease(release: () => Promise<void>): void {
  activeRelease = release
}

export function unregisterActiveLeaseRelease(release: () => Promise<void>): void {
  if (activeRelease === release) activeRelease = null
}

export async function releaseActiveLease(): Promise<void> {
  const release = activeRelease
  activeRelease = null
  if (!release) return
  try {
    await release()
  } catch {
    // 租约到期后由后端自动回收；释放失败不阻塞退出登录
  }
}
