import { webview } from '@kit.ArkWeb';
import { common } from '@kit.AbilityKit';
import xpanel from 'libxpanel.so';

/* XPanel 的鸿蒙客户端 —— 完整客户端，不是壳。

   面板本体是 Go 写的（SSH 采集、终端、告警、历史数据全在里面），这里把同一份代码
   编成 c-archive 链进 libentry.so，由 NAPI 在应用进程里启动，绑 127.0.0.1 的随机端口，
   Web 组件加载这个本地地址。所以打开就是面板，不依赖任何外部服务 ——
   和 Windows 桌面版是同一套东西，只是换了个容器。

   数据目录用 context.filesDir：认证、设置、主机列表、历史数据都落在应用自己的沙箱里。
   被监控的机器仍然是通过 SSH 连过去，跟桌面版一样在「主机」页里加。

   另外留了一条退路：万一本机的原生服务在这台设备上起不来（内核限制、签名问题…），
   fail 页里可以切到「连远程面板」，填另一台跑着 XPanel 的机器地址，行为退回上一版。 */

interface PanelHost {
  id: string;
  name: string;
  url: string;
}

@Entry
@Component
struct Index {
  // boot：起本机服务；panel：面板；fail：起不来；remote：连远程面板（退路）
  @State phase: string = 'boot';
  @State webUrl: string = '';
  @State failMsg: string = '';
  @State version: string = '';
  // remote 模式用
  @State input: string = '';
  @State busy: boolean = false;
  @State tip: string = '';
  private controller: webview.WebviewController = new webview.WebviewController();
  private port: number = 0;

  aboutToAppear(): void {
    this.boot();
  }

  /* ---------------- 起本机服务 ---------------- */

  boot(): void {
    const ctx: common.Context | undefined = this.getUIContext().getHostContext();
    if (ctx === undefined) {
      this.failMsg = '拿不到应用上下文，面板服务起不来';
      this.phase = 'fail';
      return;
    }
    try {
      this.version = xpanel.version();
      // 目录不存在时 Go 侧会 MkdirAll，这里只要保证路径可写
      const dir: string = ctx.filesDir;
      const p: number = xpanel.start(dir);
      if (p > 0) {
        this.port = p;
        this.webUrl = `http://127.0.0.1:${p}/`;
        this.phase = 'panel';
        return;
      }
      this.failMsg = xpanel.lastError();
      if (this.failMsg === '') {
        this.failMsg = '面板服务返回了无效端口';
      }
    } catch (e) {
      this.failMsg = '加载本机面板服务失败：' + JSON.stringify(e);
    }
    this.phase = 'fail';
  }

  // 返回键：面板里先退网页历史，退到顶了留在面板（本地服务没有「上一页」可回）
  onBackPress(): boolean {
    if (this.phase === 'panel') {
      try {
        if (this.controller.accessBackward()) {
          this.controller.backward();
          return true;
        }
      } catch (e) {
        // 控制器还没挂上（首帧），当作退到底
      }
      return true;
    }
    if (this.phase === 'fail' || this.phase === 'remote') {
      if (this.port > 0) {
        this.phase = 'panel';
        return true;
      }
      return false;
    }
    return false;
  }

  /* ---------------- 远程面板（退路） ---------------- */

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

  openRemote(): void {
    const url: string = this.normalize(this.input);
    if (url === '') {
      this.tip = '填一下面板地址，例如 192.168.1.10:8686';
      return;
    }
    this.input = '';
    this.tip = '';
    this.webUrl = url;
    this.phase = 'panel';
  }

  /* ---------------- 视图 ---------------- */

  build() {
    Stack() {
      if (this.phase === 'panel') {
        this.panelView()
      } else if (this.phase === 'remote') {
        this.remoteView()
      } else if (this.phase === 'fail') {
        this.failView()
      } else {
        // 起服务的那一下（几百毫秒），给个底色免得白闪
        Column({ space: 14 }) {
          LoadingProgress().width(38).height(38).color('#2563eb')
          Text('正在启动面板…').fontSize(12.5).fontColor('#8a93a0')
        }
        .width('100%')
        .height('100%')
        .justifyContent(FlexAlign.Center)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#f6f7f9')
  }

  // 面板本体：整屏交给 Web。页面自己有侧栏（宽屏）和底部胶囊页签（窄屏）。
  @Builder
  panelView() {
    Column() {
      Web({ src: this.webUrl, controller: this.controller })
        .width('100%')
        .height('100%')
        .javaScriptAccess(true)
        .domStorageAccess(true)
        .fileAccess(true)
        .onlineImageAccess(true)
        .horizontalScrollBarAccess(false)
        .onErrorReceive((event: OnErrorReceiveEvent) => {
          // 只有主文档挂了才算真失败；页面里某个图标 404 不该顶掉整屏
          if (event.request.isMainFrame() && this.webUrl.indexOf('127.0.0.1') < 0) {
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
        Text('面板服务没能启动')
          .fontSize(19)
          .fontWeight(FontWeight.Medium)
          .fontColor('#14181f')
        if (this.failMsg !== '') {
          Text(this.failMsg)
            .fontSize(12)
            .fontColor('#d94a4a')
            .maxLines(4)
            .textAlign(TextAlign.Center)
        }
        Text('这是本机内嵌的服务（不是远程连接）。重试一次；如果一直起不来，可以临时连一台跑着 XPanel 的机器。')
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
            this.phase = 'boot';
            this.failMsg = '';
            this.boot();
          })
        Button('连远程面板')
          .layoutWeight(1)
          .height(44)
          .borderRadius(10)
          .backgroundColor('#ffffff')
          .fontColor('#14181f')
          .border({ width: 1, color: '#e2e5ec' })
          .onClick(() => {
            this.phase = 'remote';
          })
      }
      .width('100%')
      .padding({ left: 24, right: 24 })
      .margin({ top: 6 })

      if (this.version !== '') {
        Text('XPanel ' + this.version)
          .fontSize(11)
          .fontColor('#b6bcc6')
          .margin({ top: 18 })
      }
    }
    .width('100%')
    .height('100%')
    .justifyContent(FlexAlign.Center)
  }

  @Builder
  remoteView() {
    Column() {
      Column({ space: 12 }) {
        Row({ space: 10 }) {
          Image($r('app.media.app_icon')).width(34).height(34)
          Column({ space: 1 }) {
            Text('XPanel').fontSize(17).fontWeight(FontWeight.Medium).fontColor('#14181f')
            Text('连另一台机器上的面板').fontSize(11).fontColor('#9ca3af')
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
            this.openRemote();
          })

        if (this.tip !== '') {
          Text(this.tip)
            .fontSize(12)
            .lineHeight(18)
            .fontColor('#d94a4a')
            .width('100%')
        }

        Button('连接')
          .width('100%')
          .height(44)
          .borderRadius(10)
          .backgroundColor('#2563eb')
          .fontColor('#ffffff')
          .onClick(() => {
            this.openRemote();
          })

        if (this.port > 0) {
          Text('返回本机面板')
            .fontSize(12.5)
            .fontColor('#2563eb')
            .width('100%')
            .margin({ top: 10 })
            .onClick(() => {
              this.phase = 'panel';
            })
        }
        Blank()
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
