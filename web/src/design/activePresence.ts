// 当前标签页内设计工作台「正在编辑」在线状态的释放回调（DEF-034 多人协作）。
// 退出登录时 AppShell 先调用 releaseActivePresence()，确保在令牌被清空前移除在线状态。

let activeRelease: (() => Promise<void>) | null = null

export function registerActivePresenceRelease(release: () => Promise<void>): void {
  activeRelease = release
}

export function unregisterActivePresenceRelease(release: () => Promise<void>): void {
  if (activeRelease === release) activeRelease = null
}

export async function releaseActivePresence(): Promise<void> {
  const release = activeRelease
  activeRelease = null
  if (!release) return
  try {
    await release()
  } catch {
    // 在线状态到期后由后端自动消失；释放失败不阻塞退出登录
  }
}
