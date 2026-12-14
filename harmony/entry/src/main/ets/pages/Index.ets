import { webview } from '@kit.ArkWeb';
import { preferences } from '@kit.ArkData';
import { http } from '@kit.NetworkKit';
import { common } from '@kit.AbilityKit';
import { BusinessError } from '@kit.BasicServicesKit';

/* XPanel 的鸿蒙客户端。

   为什么是壳而不是原生重写：XPanel 是 Go 单二进制 + 内嵌前端，界面、交互、实时曲线
   全在那台机器的 HTTP 服务上。鸿蒙应用沙箱跑不了 Linux ELF，所以这里用 Web 组件
   直接加载面板，功能与电脑上一模一样（含 WebSocket 终端、底部页签导航）。
   壳负责的是：记住面板地址、下次打开直接进面板、全屏无地址栏、返回键接管、断线兜底页。

   和 Windows 客户端的差别只有一处：Windows 版自己就是服务端（进程里带着 Go 服务），
   打开即用；鸿蒙版连的是**另一台机器上**的 XPanel，所以第一次要填一个地址。
   填的是「跑着 XPanel 的那台电脑/服务器」，不是被它监控的机器。 */

interface PanelHost {
  id: string;
  name: string;
  url: string;
}

const STORE_NAME: string = 'xpanel';
const KEY_HOSTS: string = 'hosts';
const KEY_LAST: string = 'last';

@Entry
@Component
struct Index {
  // boot：读存档；setup：地址页；panel：面板；fail：连不上
  @State phase: string = 'boot';
  @State hosts: PanelHost[] = [];
  @State webUrl: string = '';
  @State activeName: string = '';
  @State input: string = '';
  @State busy: boolean = false;
  @State tip: string = '';
  @State failMsg: string = '';
  private controller: webview.WebviewController = new webview.WebviewController();
  private store: preferences.Preferences | undefined = undefined;
  private lastUrl: string = '';

  aboutToAppear(): void {
    this.start();
  }

  // 有上次用过的地址就直接进面板，不再让人每次开机都看一遍地址页
  async start(): Promise<void> {
    await this.loadHosts();
    if (this.lastUrl !== '') {
      this.openDirect(this.lastUrl);
      return;
    }
    if (this.hosts.length === 1) {
      this.openDirect(this.hosts[0].url);
      return;
    }
    this.phase = 'setup';
  }

  // 返回键：面板里先退网页历史，退到顶了回地址页；地址页才交给系统退出
  onBackPress(): boolean {
    if (this.phase === 'panel') {
      try {
        if (this.controller.accessBackward()) {
          this.controller.backward();
          return true;
        }
      } catch (e) {
        // 控制器还没挂上（首帧），当作退到底处理
      }
      this.phase = 'setup';
      return true;
    }
    if (this.phase === 'fail') {
      this.phase = 'setup';
      return true;
    }
    return false;
  }

  /* ---------------- 存档 ---------------- */

  async loadHosts(): Promise<void> {
    try {
      // getContext() 已废弃，走 UIContext 取宿主 Context；取不到就当没有存过
      const ctx: common.Context | undefined = this.getUIContext().getHostContext();
      if (ctx === undefined) {
        return;
      }
      const st: preferences.Preferences = await preferences.getPreferences(ctx, STORE_NAME);
      this.store = st;
      const v: preferences.ValueType = await st.get(KEY_HOSTS, '[]');
      const raw: string = typeof v === 'string' ? v : '[]';
      this.hosts = JSON.parse(raw) as PanelHost[];
      const lv: preferences.ValueType = await st.get(KEY_LAST, '');
      this.lastUrl = typeof lv === 'string' ? lv : '';
    } catch (e) {
      this.hosts = [];
    }
  }

  async persist(): Promise<void> {
    const st: preferences.Preferences | undefined = this.store;
    if (st === undefined) {
      return;
    }
    try {
      await st.put(KEY_HOSTS, JSON.stringify(this.hosts));
      await st.flush();
    } catch (e) {
    }
  }

  async persistLast(url: string): Promise<void> {
    this.lastUrl = url;
    const st: preferences.Preferences | undefined = this.store;
    if (st === undefined) {
      return;
    }
    try {
      await st.put(KEY_LAST, url);
      await st.flush();
    } catch (e) {
    }
  }

  /* ---------------- 打开面板 ---------------- */

  nameOf(url: string): string {
    const hit: PanelHost | undefined = this.hosts.find((h: PanelHost) => h.url === url);
    if (hit !== undefined) {
      return hit.name;
    }
    return url.replace('http://', '').replace('https://', '');
  }

  openDirect(url: string): void {
    this.activeName = this.nameOf(url);
    this.failMsg = '';
    if (this.phase === 'panel' && this.webUrl !== '') {
      // 已经挂着 Web 实例时不要清空 webUrl 再设回来：那会重建实例并丢掉登录态
      this.webUrl = url;
      try {
        this.controller.loadUrl(url);
      } catch (e) {
      }
    } else {
      this.webUrl = url;
      this.phase = 'panel';
    }
    this.persistLast(url);
  }

  openHost(h: PanelHost): void {
    this.openDirect(h.url);
  }

  /* ---------------- 加地址 ---------------- */

  normalize(raw: string): string {
    let s: string = raw.trim();
    if (s === '') {
      return '';
    }
    if (!s.startsWith('http://') && !s.startsWith('https://')) {
      s = 'http://' + s;
    }
    while (s.endsWith('/')) {
      s = s.substring(0, s.length - 1);
    }
    return s;
  }

  // 存之前先问一下 /api/host：能回 ok 或 401（要登录）就认定是面板，
  // 免得存进去一堆打不开的地址，点开才发现是别的东西。
  async addHost(): Promise<void> {
    const url: string = this.normalize(this.input);
    if (url === '') {
      this.tip = '填一下面板地址，例如 192.168.1.10:8686';
      return;
    }
    this.busy = true;
    this.tip = '';
    const req: http.HttpRequest = http.createHttp();
    try {
      const resp: http.HttpResponse = await req.request(url + '/api/host', {
        method: http.RequestMethod.GET,
        connectTimeout: 4000,
        readTimeout: 4000
      });
      const body: string = typeof resp.result === 'string' ? resp.result : '';
      const isPanel: boolean = resp.responseCode === 200 || resp.responseCode === 401 ||
        body.indexOf('"ok"') >= 0;
      if (!isPanel) {
        this.tip = '这个地址有响应，但不像 XPanel（/api/host 没正常返回）。端口对吗？默认 8686。';
        return;
      }
      let name: string = url.replace('http://', '').replace('https://', '');
      const m = /"hostname"\s*:\s*"([^"]+)"/.exec(body);
      if (m !== null && m.length > 1) {
        name = m[1];
      }
      const exist: PanelHost | undefined = this.hosts.find((h: PanelHost) => h.url === url);
      if (exist === undefined) {
        const host: PanelHost = { id: String(new Date().getTime()), name: name, url: url };
        this.hosts = this.hosts.concat([host]);
        await this.persist();
      }
      this.input = '';
      this.openDirect(url);
    } catch (e) {
      const err: BusinessError = e as BusinessError;
      this.tip = '连不上：' + err.message + '。确认 XPanel 正在那台机器上运行、端口是 8686。';
    } finally {
      req.destroy();
      this.busy = false;
    }
  }

  async removeHost(id: string): Promise<void> {
    const gone: PanelHost[] = this.hosts.filter((h: PanelHost) => h.id === id);
    this.hosts = this.hosts.filter((h: PanelHost) => h.id !== id);
    await this.persist();
    // 删掉的正好是上次用的那台，下次启动就别再自动进它
    if (gone.length > 0 && gone[0].url === this.lastUrl) {
      this.lastUrl = '';
      const st: preferences.Preferences | undefined = this.store;
      if (st !== undefined) {
        try {
          await st.put(KEY_LAST, '');
          await st.flush();
        } catch (e) {
        }
      }
    }
  }

  /* ---------------- 视图 ---------------- */

  build() {
    Stack() {
      if (this.phase === 'panel') {
        this.panelView()
      } else if (this.phase === 'fail') {
        this.failView()
      } else if (this.phase === 'setup') {
        this.setupView()
      } else {
        // 读存档的那一下（几十毫秒），给个底色免得白闪
        Column().width('100%').height('100%').backgroundColor('#f6f7f9')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#f6f7f9')
  }

  // 面板本体：整屏交给 Web，一点自己的壳都不加。
  // 页面自己有侧栏（宽屏）和底部胶囊页签（窄屏），不需要再来一条标题栏。
  @Builder
  panelView() {
    Column() {
      Web({ src: this.webUrl, controller: this.controller })
        .width('100%')
        .height('100%')
        .javaScriptAccess(true)
        .domStorageAccess(true)
        .fileAccess(true)
        .horizontalScrollBarAccess(false)
        .onErrorReceive((event: OnErrorReceiveEvent) => {
          // 只有主文档挂了才算「连不上」；页面里某个图标 404 不该顶掉整屏
          if (event.request.isMainFrame()) {
            this.failMsg = event.error.getErrorInfo();
            this.phase = 'fail';
          }
        })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  failView() {
    Column() {
      Column({ space: 14 }) {
        Image($r('app.media.app_icon'))
          .width(56)
          .height(56)
        Text('连不上这台面板')
          .fontSize(19)
          .fontWeight(FontWeight.Medium)
          .fontColor('#14181f')
        Text(this.webUrl)
          .fontSize(12.5)
          .fontColor('#6b7280')
        if (this.failMsg !== '') {
          Text(this.failMsg)
            .fontSize(12)
            .fontColor('#d94a4a')
            .maxLines(3)
            .textAlign(TextAlign.Center)
        }
        Text('确认那台机器开着、XPanel 还在运行、手机和它在同一个网络里；地址里的端口默认 8686。')
          .fontSize(12.5)
          .lineHeight(20)
          .fontColor('#8a93a0')
          .textAlign(TextAlign.Center)
          .margin({ top: 2 })
      }
      .padding(24)
      .width('100%')
      .alignItems(HorizontalAlign.Center)

      Row({ space: 10 }) {
        Button('重试')
          .layoutWeight(1)
          .height(44)
          .borderRadius(10)
          .backgroundColor('#2563eb')
          .fontColor('#ffffff')
          .onClick(() => {
            this.phase = 'panel';
          })
        Button('换个地址')
          .layoutWeight(1)
          .height(44)
          .borderRadius(10)
          .backgroundColor('#ffffff')
          .fontColor('#14181f')
          .border({ width: 1, color: '#e2e5ec' })
          .onClick(() => {
            this.input = this.webUrl;
            this.phase = 'setup';
          })
      }
      .width('100%')
      .padding({ left: 24, right: 24 })
      .margin({ top: 6 })
    }
    .width('100%')
    .height('100%')
    .justifyContent(FlexAlign.Center)
  }

  @Builder
  setupView() {
    Column() {
      Column({ space: 12 }) {
        Row({ space: 10 }) {
          Image($r('app.media.app_icon')).width(34).height(34)
          Column({ space: 1 }) {
            Text('XPanel').fontSize(17).fontWeight(FontWeight.Medium).fontColor('#14181f')
            Text('服务器面板').fontSize(11).fontColor('#9ca3af')
          }
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .margin({ top: 18, bottom: 6 })

        Text('填运行 XPanel 的那台机器')
          .fontSize(20)
          .fontWeight(FontWeight.Medium)
          .fontColor('#14181f')
          .width('100%')
        Text('是装了 XPanel 的电脑 / 服务器，不是它监控的那台。地址形如 http://192.168.1.10:8686，在电脑上「软件设置 → 网络 → 手机 / 平板访问」里能直接看到。')
          .fontSize(12.5)
          .lineHeight(20)
          .fontColor('#6b7280')
          .width('100%')

        TextInput({ placeholder: '192.168.1.10:8686', text: this.input })
          .type(InputType.URL)
          .height(46)
          .borderRadius(10)
          .backgroundColor('#ffffff')
          .border({ width: 1, color: '#e2e5ec' })
          .margin({ top: 4 })
          .onChange((v: string) => {
            this.input = v;
          })
          .onSubmit(() => {
            this.addHost();
          })

        if (this.tip !== '') {
          Text(this.tip)
            .fontSize(12)
            .lineHeight(18)
            .fontColor('#d94a4a')
            .width('100%')
        }

        Button(this.busy ? '正在连接…' : '连接')
          .width('100%')
          .height(44)
          .borderRadius(10)
          .backgroundColor(this.busy ? '#93b4f6' : '#2563eb')
          .fontColor('#ffffff')
          .enabled(!this.busy)
          .onClick(() => {
            this.addHost();
          })

        if (this.hosts.length > 0) {
          Text('用过的面板')
            .fontSize(11.5)
            .fontColor('#9ca3af')
            .width('100%')
            .margin({ top: 10 })
          ForEach(this.hosts, (h: PanelHost) => {
            Row() {
              Column({ space: 3 }) {
                Text(h.name).fontSize(14.5).fontColor('#14181f').maxLines(1)
                Text(h.url).fontSize(11).fontColor('#9ca3af').maxLines(1)
              }
              .alignItems(HorizontalAlign.Start)
              .layoutWeight(1)
              // 「打开」挂在左半边，删除独立响应：ClickEvent 没有 stopPropagation，
              // 靠布局分区来分离两件事，别指望事件冒泡的开关。
              .onClick(() => {
                this.openHost(h);
              })

              Text('删除')
                .fontSize(12)
                .fontColor('#d94a4a')
                .padding(8)
                .onClick(() => {
                  this.removeHost(h.id);
                })
            }
            .width('100%')
            .padding(12)
            .backgroundColor('#ffffff')
            .borderRadius(10)
            .border({ width: 1, color: '#eef0f3' })
            .margin({ bottom: 8 })
          }, (h: PanelHost) => h.id)
        }

        Blank()

        Text('面板里按返回键回到这一页，再按一次退出')
          .fontSize(11)
          .fontColor('#b6bcc6')
          .width('100%')
          .textAlign(TextAlign.Center)
          .margin({ bottom: 6 })
      }
      .width('100%')
      .height('100%')
      .padding({ left: 20, right: 20 })
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .height('100%')
  }
}
