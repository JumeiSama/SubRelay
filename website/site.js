// 静态样例只用于说明各协议的请求结构，切换时无需访问本机服务或提供密钥。
const promptText = '用一句话解释什么是 API。'
const samples = [
  ['/v1/responses', {model:'gpt-4.1',input:promptText}, 'OpenAI', 'API 是一组约定，让不同的软件可以互相请求数据或功能。'],
  ['/v1/messages', {model:'claude-sonnet-4-5',max_tokens:128,messages:[{role:'user',content:promptText}]}, 'Anthropic', 'API 就像菜单，告诉程序能点什么、怎么点，以及会收到什么。'],
  ['/v1beta/models/gemini-2.5-flash:generateContent', {contents:[{parts:[{text:promptText}]}]}, 'Google', 'API 让一个程序能调用另一个程序的能力，无需了解它的内部实现。']
]

function selectModel(index) {
  const [path, body, provider, answer] = samples[index]

  document.querySelector('#path').textContent = path
  document.querySelector('#provider').textContent = provider
  document.querySelector('#answer').textContent = answer
  // 保留可复制的有效 JSON，长数组在小屏幕上自然换行。
  const pre = document.querySelector('#body')
  pre.replaceChildren('{\n')
  Object.entries(body).forEach(([key,value],i,entries)=>{
    const field = document.createElement('span')
    field.textContent = JSON.stringify(key)
    const data = document.createElement('strong')
    data.textContent = JSON.stringify(value)
    pre.append('  ',field,': ',data,i===entries.length-1?'\n':',\n')
  })
  pre.append('}')
}

// 复用桌面版的控件。只从页面读取演示地址和下载链接，演示的开关不会调用管理接口。
// 玻璃控件通过根节点识别外观。页面跟随系统，截图预览仍可独立切换。
const scheme = matchMedia('(prefers-color-scheme: dark)')
const syncAppearance = () => document.documentElement.classList.toggle('dark', scheme.matches)
syncAppearance()
scheme.addEventListener('change', syncAppearance)
const mount = selector => window.SubRelayGlass.mount(document.querySelector(selector))
// 两个平台都以原生链接为准。禁用脚本时仍能下载，启用玻璃控件时也不会混用平台名称与安装包。
for (const host of document.querySelectorAll('.download')) {
  const link = host.querySelector('a')
  const { href, textContent: label } = link
  window.SubRelayGlass.mount(host).update({kind: 'download', href, label, size: 'lg'})
}

const rows = [
  ['OpenAI', 'GPT', '#0a9e89', 'M0 27L8 23 16 26 24 11 32 18 40 13 48 21 56 20 64 5 72 13 80 10 88 17 96 14 104 3 112 9 120 5'],
  ['Claude', 'Anthropic', '#d67548', 'M0 24L8 25 16 14 24 17 32 8 40 13 48 10 56 20 64 18 72 25 80 21 88 8 96 13 104 10 112 16 120 12'],
  ['Gemini', 'Google', '#5160e4', 'M0 22L8 18 16 21 24 17 32 24 40 18 48 22 56 10 64 6 72 14 80 12 88 22 96 15 104 21 112 8 120 7']
]
const enabled = [true, true, false]
rows.forEach(([name, model, color, path], index) => {
  const row = document.createElement('div')
  row.className = 'provider'
  // 仅插入本文件内固定的品牌图形和示意趋势，不接收外部数据。
  row.innerHTML = `
    <img alt="" width="32" height="32" src="${name.toLowerCase()}.svg">
    <div><strong>${name}</strong><small></small></div>
    <svg aria-hidden="true" viewBox="0 0 120 36" fill="none">
      <linearGradient id="fade${index}" x2="0" y2="1">
        <stop stop-color="${color}" stop-opacity=".24"/><stop offset="1" stop-color="${color}" stop-opacity="0"/>
      </linearGradient>
      <path d="${path}V36H0Z" fill="url(#fade${index})"/>
      <path d="${path}" stroke="${color}" stroke-linejoin="round" stroke-width="2"/>
    </svg>
    <div class="flip"></div>`
  document.querySelector('#providers').append(row)
  const toggle = window.SubRelayGlass.mount(row.querySelector('.flip'))
  function change(value) {
    enabled[index] = value
    row.classList.toggle('paused', !value)
    row.querySelector('small').textContent = model + (value ? ' · 调度中' : ' · 已暂停')
    toggle.update({kind:'switch', label:name + ' 调度', value, change, size:'md'})
    document.querySelector('#status').textContent = enabled.filter(Boolean).length + ' / 3 参与调度'
  }
  change(enabled[index])
})

const copy = mount('#copy-url')
let resetCopy
function renderCopy(copied) {
  copy.update({kind:'copy', label:copied ? '已复制' : '复制', title:'复制示例地址', size:'sm', copied, press:async () => {
    const notice = document.querySelector('#notice')
    clearTimeout(resetCopy)
    try {
      await navigator.clipboard.writeText(document.querySelector('.endpoint code').textContent)
      notice.textContent = '示例地址已复制'
      renderCopy(true)
    } catch {
      notice.textContent = '请选中上方地址，手动复制'
    }
    resetCopy = setTimeout(() => { notice.textContent = ''; renderCopy(false) }, 2200)
  }})
}
renderCopy(false)

// 静态页面保留单一选中值，按钮、截图链接和示例内容同步更新。
function tabs(id, label, names, initial, select) {
  const control = mount(id)
  const options = names.map((label, i) => ({label, value:String(i)}))
  function change(value) {
    control.update({kind:'tabs', label, options, value, change, size:'md'})
    select(Number(value))
  }
  change(String(initial))
}
tabs('#models', '选择接口示例', ['GPT','Claude','Gemini'], 0, selectModel)
tabs('#mode', '控制台截图外观', ['浅色','深色'], Number(scheme.matches), index => {
  // 复用 HTML 中的版本参数，避免切换外观时读到旧版本的缓存图。
  const src = document.querySelector('#shot').src.replace(/console-(light|dark)\.png/, index ? 'console-dark.png' : 'console-light.png')
  document.querySelector('#shot').src = src
  document.querySelector('#full').href = src
})
