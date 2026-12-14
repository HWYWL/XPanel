/**
 * 进程内的面板服务（Go 编成 c-archive 后链进 libentry.so）。
 */
declare const xpanel: {
  /**
   * 启动面板服务，返回本地端口；失败返回 -1，原因看 lastError()。
   * 重复调用只会真正启动一次。
   * @param dataDir 可写目录，认证/设置/主机列表/历史数据都写在这里（一般是 context.filesDir）
   */
  start(dataDir: string): number;

  /** 版本号，和 Windows 桌面版同一个常量 */
  version(): string;

  /** 上一次 start 失败的原因；成功时是空串 */
  lastError(): string;
};

export default xpanel;
