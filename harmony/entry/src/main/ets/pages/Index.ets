import { webview } from '@kit.ArkWeb';
import { preferences } from '@kit.ArkData';
import { http } from '@kit.NetworkKit';
import { common } from '@kit.AbilityKit';
import { BusinessError } from '@kit.BasicServicesKit';

/* XPanel 的鸿蒙客户端。

   为什么是壳而不是原生重写：XPanel 是 Go 单二进制 + 服务端渲染前的那套原生前端，
   界面、交互、实时曲线全在家里那台机器的 HTTP 服务上。鸿蒙应用沙箱跑不了 Linux ELF，
   所以这里用 Web 组件直接加载面板，功能与浏览器里一模一样（含 WebSocket 终端）。
   壳负责的是：记住多台面板地址、探活、全屏无地址栏、返回键接管。 */

interface PanelHost {
  id: string;
  name: string;
  url: string;
}

const STORE_NAME: string = 'xpanel';
const KEY_HOSTS: string = 'hosts';

@Entry
@Component
struct Index {
  @State hosts: PanelHost[] = [];
  @State activeUrl: string = '';
  @State activeName: string = '';
  @State input: string = '';
  @State busy: boolean = false;
  @State tip: string = '';
  private controller: webview.WebviewController = new webview.WebviewController();
  private store: preferences.Preferences | undefined = undefined;

  aboutToAppear(): void {
    this.loadHosts();
  }

  // 返回键先走 Web 历史，退到顶了再回主机列表；在列表页才交给系统退出
  onBackPress(): boolean {
    if (this.activeUrl === '') {
      return false;
    }
    if (this.controller.accessBackward()) {
      this.controller.backward();
    } else {
      this.activeUrl = '';
      this.activeName = '';
    }
    return true;
  }

  async loadHosts(): Promise<void> {
    try {
      // getContext() 已废弃，走 UIContext 取宿主 Context；取不到就当没有存过
      const ctx: common.Context | undefined = this.getUIContext().getHostContext();
      if (ctx === undefined) {
        this.hosts = [];
        return;
      }
      const st: preferences.Preferences = await preferences.getPreferences(ctx, STORE_NAME);
      this.store = st;
      const v: preferences.ValueType = await st.get(KEY_HOSTS, '[]');
      const raw: string = typeof v === 'string' ? v : '[]';
      this.hosts = JSON.parse(raw) as PanelHost[];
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

  // 加地址前先问一下 /api/host：能回 ok 或 401（要登录）就认定是面板，
  // 免得存进去一堆打不开的地址，点开才发现是别的东西。
  async addHost(): Promise<void> {
    const url: string = this.normalize(this.input);
    if (url === '') {
      this.tip = '填一下面板地址，例如 192.168.1.10:8080';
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
        this.tip = '这个地址不像 XPanel（/api/host 没有正常返回）';
        return;
      }
      let name: string = url.replace('http://', '').replace('https://', '');
      const m = /"hostname"\s*:\s*"([^"]+)"/.exec(body);
      if (m !== null && m.length > 1) {
        name = m[1];
      }
      const host: PanelHost = { id: String(new Date().getTime()), name: name, url: url };
      this.hosts = this.hosts.concat([host]);
      await this.persist();
      this.input = '';
      this.openHost(host);
    } catch (e) {
      const err: BusinessError = e as BusinessError;
      this.tip = '连不上：' + err.message;
    } finally {
      req.destroy();
      this.busy = false;
    }
  }

  openHost(h: PanelHost): void {
    this.activeName = h.name;
    if (this.activeUrl === '') {
      this.activeUrl = h.url;
    } else {
      // 已经挂着 Web 实例时不要清空 activeUrl 再设回来：那会重建实例并丢掉登录态
      this.controller.loadUrl(h.url);
    }
  }

  async removeHost(id: string): Promise<void> {
    this.hosts = this.hosts.filter((h: PanelHost) => h.id !== id);
    await this.persist();
  }

  build() {
    Column() {
      if (this.activeUrl === '') {
        this.hostList()
      } else {
        this.panelView()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#ffffff')
  }

  @Builder
  hostList() {
    Column({ space: 14 }) {
      Column({ space: 4 }) {
        Text('XPanel').fontSize(30).fontWeight(FontWeight.Bold).fontColor('#111827')
        Text('连上你的 Linux 机器，服务器上什么都不用装')
          .fontSize(13).fontColor('#6b7280')
      }
      .alignItems(HorizontalAlign.Start)
      .width('100%')
      .margin({ top: 36, bottom: 8 })

      TextInput({ placeholder: '192.168.1.10:8080', text: this.input })
        .type(InputType.URL)
        .height(46)
        .borderRadius(10)
        .backgroundColor('#f3f4f6')
        .onChange((v: string) => {
          this.input = v;
        })
        .onSubmit(() => {
          this.addHost();
        })

      if (this.tip !== '') {
        Text(this.tip).fontSize(12).fontColor('#d94a4a').width('100%')
      }

      Button(this.busy ? '正在连接…' : '连接')
        .width('100%')
        .height(46)
        .borderRadius(10)
        .backgroundColor('#2563eb')
        .enabled(!this.busy)
        .onClick(() => {
          this.addHost();
        })

      if (this.hosts.length > 0) {
        Text('已保存').fontSize(12).fontColor('#9ca3af').width('100%').margin({ top: 10 })
        List({ space: 8 }) {
          ForEach(this.hosts, (h: PanelHost) => {
            ListItem() {
              Row() {
                Column({ space: 2 }) {
                  Text(h.name).fontSize(15).fontColor('#111827')
                  Text(h.url).fontSize(11).fontColor('#9ca3af')
                }
                .alignItems(HorizontalAlign.Start)
                .layoutWeight(1)
                // 「打开」挂在左半边，删除按钮独立响应：ClickEvent 没有 stopPropagation，
                // 靠布局分区来分离两件事，别指望事件冒泡的开关。
                .onClick(() => {
                  this.openHost(h);
                })

                Text('删除')
                  .fontSize(12)
                  .fontColor('#d94a4a')
                  .padding(6)
                  .onClick(() => {
                    this.removeHost(h.id);
                  })
              }
              .width('100%')
              .padding(12)
              .backgroundColor('#f9fafb')
              .borderRadius(10)
            }
          }, (h: PanelHost) => h.id)
        }
        .layoutWeight(1)
        .width('100%')
      }
    }
    .width('100%')
    .height('100%')
    .padding({ left: 20, right: 20, top: 8, bottom: 16 })
  }

  @Builder
  panelView() {
    Column() {
      Row() {
        Text('‹')
          .fontSize(26)
          .fontColor('#2563eb')
          .width(44)
          .textAlign(TextAlign.Center)
          .onClick(() => {
            if (this.controller.accessBackward()) {
              this.controller.backward();
            } else {
              this.activeUrl = '';
              this.activeName = '';
            }
          })

        Text(this.activeName)
          .fontSize(14)
          .fontColor('#111827')
          .layoutWeight(1)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })

        Text('⟳')
          .fontSize(18)
          .fontColor('#2563eb')
          .width(44)
          .textAlign(TextAlign.Center)
          .onClick(() => {
            this.controller.refresh();
          })

        Text('☰')
          .fontSize(18)
          .fontColor('#2563eb')
          .width(44)
          .textAlign(TextAlign.Center)
          .onClick(() => {
            this.activeUrl = '';
            this.activeName = '';
          })
      }
      .width('100%')
      .height(48)
      .padding({ left: 4, right: 4 })
      .backgroundColor('#ffffff')

      Divider().color('#e5e7eb')

      Web({ src: this.activeUrl, controller: this.controller })
        .width('100%')
        .layoutWeight(1)
        .javaScriptAccess(true)
        .domStorageAccess(true)
        .fileAccess(true)
    }
    .width('100%')
    .height('100%')
  }
}
