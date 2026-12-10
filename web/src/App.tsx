import { useEffect, useMemo, useRef, useState, type CSSProperties, type FormEvent } from "react"
import { Activity, ArrowDown, ArrowUp, BarChart3, CandlestickChart, ChevronDown, LayoutDashboard, LineChart, ListOrdered, RefreshCw, Search, Settings2, WalletCards } from "lucide-react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Separator } from "@/components/ui/separator"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { supabaseAuthConfigured, supabaseClient } from "@/lib/supabase"

const globalIndices = [
  { symbol: "FOREXCOM:SPXUSD", label: "S&P 500", region: "United States" },
  { symbol: "FOREXCOM:NSXUSD", label: "Nasdaq 100", region: "United States" },
  { symbol: "FOREXCOM:DJI", label: "Dow Jones", region: "United States" },
  { symbol: "CITYINDEX:INDIA50CFD", label: "India 50 CFD", region: "India · CFD proxy" },
  { symbol: "INDEX:NKY", label: "Nikkei 225", region: "Japan" },
  { symbol: "INDEX:DEU40", label: "DAX", region: "Germany" },
  { symbol: "FOREXCOM:UKXGBP", label: "FTSE 100", region: "United Kingdom" },
]

function LiveIndices() {
  const [selected, setSelected] = useState(globalIndices[0])
  const host = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const element = host.current
    if (!element) return
    element.replaceChildren()
    const content = document.createElement("div")
    content.className = "tradingview-widget-container__widget"
    const script = document.createElement("script")
    script.src = "https://s3.tradingview.com/external-embedding/embed-widget-advanced-chart.js"
    script.async = true
    script.textContent = JSON.stringify({ autosize: true, symbol: selected.symbol, interval: "D", timezone: "Etc/UTC", theme: "dark", style: "1", locale: "en", allow_symbol_change: false, calendar: false, hide_side_toolbar: true, hide_top_toolbar: false, hide_legend: false, hide_volume: false, details: false, hotlist: false, save_image: false, backgroundColor: "#090909", gridColor: "rgba(255,255,255,0.06)", withdateranges: true, compareSymbols: [], studies: [], support_host: "https://www.tradingview.com" })
    element.append(content, script)
    return () => element.replaceChildren()
  }, [selected])
  return <section className="indices-panel" id="markets"><div className="indices-heading"><div><strong>Global indices</strong><span>{selected.region} · TradingView</span></div><span className="indices-live-label">Provider quotes may be delayed</span></div><div className="indices-selector" role="group" aria-label="Choose a global index">{globalIndices.map(index => <Button key={index.symbol} size="sm" variant={index.symbol === selected.symbol ? "default" : "outline"} aria-pressed={index.symbol === selected.symbol} onClick={() => setSelected(index)}>{index.label}</Button>)}</div><div className="tradingview-widget-container" ref={node => { host.current = node }} aria-label={`${selected.label} TradingView chart`}/><a className="index-attribution" href={`https://www.tradingview.com/symbols/${selected.symbol.replace(":", "-")}/`} target="_blank" rel="noreferrer">{selected.label} chart by TradingView ↗</a></section>
}

type Instrument = { symbol: string; name: string; price: number; change: number; open: number; high: number; low: number; volume: string }
const instruments: Instrument[] = [
  { symbol: "BTC-USDT", name: "Bitcoin / Tether", price: 0, change: 0, open: 0, high: 0, low: 0, volume: "—" },
  { symbol: "ETH-USDT", name: "Ethereum / Tether", price: 0, change: 0, open: 0, high: 0, low: 0, volume: "—" },
  { symbol: "SOL-USDT", name: "Solana / Tether", price: 0, change: 0, open: 0, high: 0, low: 0, volume: "—" },
  { symbol: "XRP-USDT", name: "XRP / Tether", price: 0, change: 0, open: 0, high: 0, low: 0, volume: "—" },
]
const money = (n: number) => !Number.isFinite(n) || n <= 0 ? "—" : n.toLocaleString("en-US", { minimumFractionDigits: n < 1 ? 4 : 2, maximumFractionDigits: n < 1 ? 4 : 2 })

export default function App() {
  const [markets, setMarkets] = useState(instruments)
  const [instrument, setInstrument] = useState(instruments[2])
  const [query, setQuery] = useState("")
  const instrumentSearchRef = useRef<HTMLInputElement>(null)
  const [timeframe, setTimeframe] = useState("1D")
  const [apiBase, setApiBase] = useState(() => localStorage.getItem("qq-exchange-api-base") || "")
  const [liveFeed, setLiveFeed] = useState(false)
  const [chartValues, setChartValues] = useState<number[]>([])
  const [apiKey, setApiKey] = useState(() => localStorage.getItem("qq-exchange-paper-key") || "")
  const [accessToken, setAccessToken] = useState("")
  const [authEmail, setAuthEmail] = useState("")
  const [authPassword, setAuthPassword] = useState("")
  const [authOpen, setAuthOpen] = useState(false)
  const [authMode, setAuthMode] = useState<"signIn" | "signUp">("signIn")
  const [authUserEmail, setAuthUserEmail] = useState("")
  const [, setProgress] = useState<{ xp: number; level: number; badges: string[] } | null>(null)
  const [balances, setBalances] = useState<{ asset: string; available_atoms: number; reserved_atoms: number }[]>([])
  const [side, setSide] = useState<"BUY" | "SELL">("BUY")
  const [price, setPrice] = useState("")
  const [priceDirty, setPriceDirty] = useState(false)
  const [quantity, setQuantity] = useState("2")
  const [orderId, setOrderId] = useState("")
  const [orderStatus, setOrderStatus] = useState("Connect an API to submit paper orders.")
  const [cancelStatus, setCancelStatus] = useState("")
  const [book, setBook] = useState<{ asks: { price_ticks: number; quantity_atoms: number; orders: number }[]; bids: { price_ticks: number; quantity_atoms: number; orders: number }[] } | null>(null)
  const [trades, setTrades] = useState<{ symbol: string; price_ticks: number; quantity_atoms: number }[]>([])
  const [connected, setConnected] = useState(false)
  const [apiMessage, setApiMessage] = useState("")

  const filtered = useMemo(() => markets.filter(x => x.symbol.toLowerCase().includes(query.toLowerCase()) || x.name.toLowerCase().includes(query.toLowerCase())), [markets, query])
  useEffect(() => {
    function focusMarketSearch(event: KeyboardEvent) {
      const target = event.target as HTMLElement | null
      const editing = target?.matches("input, textarea, select, [contenteditable='true']")
      if (((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k") || (event.key === "/" && !editing)) {
        event.preventDefault()
        instrumentSearchRef.current?.focus()
        instrumentSearchRef.current?.select()
      }
    }
    window.addEventListener("keydown", focusMarketSearch)
    return () => window.removeEventListener("keydown", focusMarketSearch)
  }, [])
  useEffect(() => { if (!priceDirty) setPrice(instrument.price > 0 ? String(Math.round(instrument.price * 10_000)) : "") }, [instrument, priceDirty])
  useEffect(() => {
    let active = true
    const intervals: Record<string, string> = { "1D": "15m", "1W": "2h", "1M": "12h", "3M": "1d", "1Y": "1w" }
    const binanceSymbol = instrument.symbol.replace("-", "")
    void fetch(`https://api.binance.com/api/v3/klines?symbol=${binanceSymbol}&interval=${intervals[timeframe]}&limit=70`)
      .then(response => { if (!response.ok) throw new Error(`Binance history returned ${response.status}`); return response.json() })
      .then((rows: unknown[][]) => { if (active) setChartValues(rows.map(row => Number(row[4])).filter(Number.isFinite)) })
      .catch(() => { if (active) setChartValues([]) })
    return () => { active = false }
  }, [instrument.symbol, timeframe])
  useEffect(() => {
    if (!supabaseClient) return
    let active = true
    void supabaseClient.auth.getSession().then(({ data }) => {
      if (!active) return
      setAccessToken(data.session?.access_token ?? "")
      setAuthUserEmail(data.session?.user.email || (data.session?.user.is_anonymous ? "Demo trader" : ""))
    })
    const { data: { subscription } } = supabaseClient.auth.onAuthStateChange((_event, session) => {
      setAccessToken(session?.access_token ?? "")
      setAuthUserEmail(session?.user.email || (session?.user.is_anonymous ? "Demo trader" : ""))
      if (!session) setProgress(null)
    })
    return () => { active = false; subscription.unsubscribe() }
  }, [])
  useEffect(() => {
    setLiveFeed(false); setBook(null); setTrades([])
    let socket: WebSocket | undefined
    let reconnectTimer = 0
    let attempt = 0
    let closed = false
    const marketNames: Record<string, string> = { BTCUSDT: "BTC-USDT", ETHUSDT: "ETH-USDT", SOLUSDT: "SOL-USDT", XRPUSDT: "XRP-USDT" }
    const connect = () => {
      const streamNames = Object.keys(marketNames).flatMap(symbol => [`${symbol.toLowerCase()}@ticker`, `${symbol.toLowerCase()}@depth5@100ms`, `${symbol.toLowerCase()}@trade`])
      socket = new WebSocket(`wss://stream.binance.com:9443/stream?streams=${streamNames.join("/")}`)
      socket.onopen = () => { attempt = 0; setLiveFeed(true) }
      socket.onmessage = event => {
        try {
          const message = JSON.parse(String(event.data))
          const payload = message.data
          const streamSymbol = String(message.stream || "").split("@")[0].toUpperCase()
          const symbol = marketNames[String(payload?.s || streamSymbol).toUpperCase()]
          if (!symbol) return
          if (payload?.e === "24hrTicker") {
            const next = { symbol, price: Number(payload.c), change: Number(payload.P), open: Number(payload.o), high: Number(payload.h), low: Number(payload.l), volume: Number(payload.q).toLocaleString("en-US", { notation: "compact", maximumFractionDigits: 1 }) }
            if (!Number.isFinite(next.price) || next.price <= 0) return
            setMarkets(current => current.map(item => item.symbol === symbol ? { ...item, ...next } : item))
            setInstrument(current => current.symbol === symbol ? { ...current, ...next } : current)
            if (symbol === instrument.symbol) setChartValues(current => current.length ? [...current.slice(0, -1), next.price] : [next.price])
          } else if (payload?.bids && payload?.asks) {
            const toLevels = (levels: string[][], side: "asks" | "bids") => levels.map(([p, q]) => ({ price_ticks: Math.round(Number(p) * 10_000), quantity_atoms: Math.round(Number(q) * 100_000_000), orders: 0 })).sort((a, b) => side === "asks" ? a.price_ticks - b.price_ticks : b.price_ticks - a.price_ticks)
            if (symbol === instrument.symbol) setBook({ asks: toLevels(payload.asks, "asks"), bids: toLevels(payload.bids, "bids") })
          } else if (payload?.e === "trade") {
            if (symbol === instrument.symbol) setTrades(current => [{ symbol, price_ticks: Math.round(Number(payload.p) * 10_000), quantity_atoms: Math.round(Number(payload.q) * 100_000_000) }, ...current].slice(0, 10))
          }
        } catch { /* Ignore malformed or partial provider frames. */ }
      }
      socket.onerror = () => socket?.close()
      socket.onclose = () => {
        setLiveFeed(false)
        if (closed) return
        setMarkets(current => current.map(item => ({ ...item, price: 0, change: 0, open: 0, high: 0, low: 0, volume: "—" })))
        setBook(null); setTrades([])
        attempt += 1
        reconnectTimer = window.setTimeout(connect, Math.min(30_000, 1000 * 2 ** Math.min(attempt, 5)) + Math.random() * 800)
      }
    }
    connect()
    return () => { closed = true; window.clearTimeout(reconnectTimer); socket?.close() }
  }, [instrument.symbol])

  function chartPath() {
    if (!chartValues.length) return ""
    const lo = Math.min(...chartValues), hi = Math.max(...chartValues), span = hi - lo || 1
    return chartValues.map((value, i) => `${i ? "L" : "M"}${(i * 700 / Math.max(1, chartValues.length - 1)).toFixed(1)},${(220 - (value - lo) / span * 195).toFixed(1)}`).join(" ")
  }
  async function refresh() {
    const base = apiBase.trim().replace(/\/$/, "")
    if (!base) { setConnected(false); setApiMessage("Paper-trading API not connected."); return }
    try {
      const response = await fetch(`${base}/healthz`)
      if (!response.ok) throw new Error(`API returned ${response.status}`)
      setConnected(true); setApiMessage("Paper-trading API connected")
    } catch (error) { setConnected(false); setApiMessage(`Paper-trading API unavailable · ${String(error)}`) }
  }
  useEffect(() => { void refresh(); if (!apiBase) return; const id = window.setInterval(() => void refresh(), 5000); return () => window.clearInterval(id) }, [instrument, apiBase])
  useEffect(() => { const base = apiBase.trim().replace(/\/$/, ""); if (!base || (!accessToken && !apiKey)) return; void loadAccountState(base) }, [apiBase, apiKey, accessToken])
  async function submitOrder(event: FormEvent<HTMLFormElement>) {
    event.preventDefault(); const base = apiBase.trim().replace(/\/$/, "")
    if (!base) { setOrderStatus("Connect an API first. No order was sent."); return }
    setOrderStatus("Submitting paper order…")
    try {
      const headers: Record<string, string> = { "Content-Type": "application/json", "Idempotency-Key": crypto.randomUUID() }
      if (accessToken) headers.Authorization = `Bearer ${accessToken}`
      else if (apiKey) headers["X-API-Key"] = apiKey
      const response = await fetch(`${base}/api/orders`, { method: "POST", headers, body: JSON.stringify({ symbol: instrument.symbol, side, price_ticks: Number(price), quantity_atoms: Number(quantity) }) })
      const result = await response.json(); if (!response.ok) throw new Error(result.error || response.statusText)
      setOrderId(result.order.id); setOrderStatus(`${result.order.status} · ${result.trades.length} fill(s) · order ${result.order.id}`); await refresh(); if (accessToken || apiKey) await loadAccountState(base)
    } catch (error) { setOrderStatus(`Order failed: ${String(error)}`) }
  }
  async function cancelOrder() {
    const base = apiBase.trim().replace(/\/$/, "")
    if (!orderId) { setCancelStatus("Enter an order ID first."); return }
    if (!base) { setCancelStatus("Connect an API to cancel an order."); return }
    try { const headers: Record<string, string> = {}; if (accessToken) headers.Authorization = `Bearer ${accessToken}`; else if (apiKey) headers["X-API-Key"] = apiKey; const response = await fetch(`${base}/api/orders/${encodeURIComponent(orderId)}`, { method: "DELETE", headers }); const result = await response.json(); if (!response.ok) throw new Error(result.error || response.statusText); setCancelStatus(`${result.status} · ${result.id}`); await refresh(); if (accessToken || apiKey) await loadAccountState(base) }
    catch (error) { setCancelStatus(String(error)) }
  }
  async function loadAccountState(base: string) {
    const headers: Record<string, string> = {}; if (accessToken) headers.Authorization = `Bearer ${accessToken}`; else if (apiKey) headers["X-API-Key"] = apiKey
    try { const [balanceResponse, progressResponse] = await Promise.all([fetch(`${base}/api/accounts/me/balances`, { headers }), fetch(`${base}/api/accounts/me/progress`, { headers })]); if (balanceResponse.ok) { const result = await balanceResponse.json(); setBalances(result.balances ?? []) }; if (progressResponse.ok) setProgress(await progressResponse.json()) } catch { /* Keep last known account snapshot while the backend reconnects. */ }
  }
  async function createPaperAccount() {
    const base = apiBase.trim().replace(/\/$/, "")
    if (!base) { setApiMessage("Connect the backend first to create a paper account."); return }
    if (supabaseAuthConfigured && !accessToken) { setApiMessage("Sign in or create an account first."); return }
    try { const authHeaders: Record<string, string> = {}; if (accessToken) authHeaders.Authorization = `Bearer ${accessToken}`; const response = await fetch(`${base}/api/accounts`, { method: "POST", headers: authHeaders }); const result = await response.json(); if (!response.ok) throw new Error(result.error || response.statusText); if (result.api_key) { setApiKey(result.api_key); localStorage.setItem("qq-exchange-paper-key", result.api_key) }; setBalances(result.balances ?? []); setApiMessage("Paper account ready · 1,000,000 USDT simulated starting balance."); await loadAccountState(base) }
    catch (error) { setApiMessage(`Account setup failed · ${String(error)}`) }
  }
  async function authenticate(mode: "signIn" | "signUp") {
    if (!supabaseClient) { setApiMessage("Supabase auth is not configured in this deployment."); return }
    if (!authEmail.trim() || authPassword.length < 8) { setApiMessage("Enter an email and a password with at least 8 characters."); return }
    const result = mode === "signUp"
      ? await supabaseClient.auth.signUp({ email: authEmail.trim(), password: authPassword })
      : await supabaseClient.auth.signInWithPassword({ email: authEmail.trim(), password: authPassword })
    if (result.error) { setApiMessage(result.error.message); return }
    if (mode === "signUp" && !result.data.session) setApiMessage("Account created. Confirm your email, then sign in.")
    else { setApiMessage(mode === "signUp" ? "Account created. Create your 1,000,000 USDT paper account." : "Signed in. Create or load your paper account."); setAuthOpen(false) }
  }
  async function continueAsDemo() {
    if (!supabaseClient) { setApiMessage("Supabase auth is not configured in this deployment."); return }
    setApiMessage("Starting your demo trading session…")
    const { error } = await supabaseClient.auth.signInAnonymously()
    if (error) { setApiMessage(`Demo sign-in unavailable · ${error.message}`); return }
    setApiMessage("Demo session ready. Create your $1,000,000 simulated trading account.")
    setAuthOpen(false)
  }  async function signOut() { if (supabaseClient) await supabaseClient.auth.signOut(); setAccessToken(""); setAuthUserEmail(""); setProgress(null); setApiMessage("Signed out.") }
  const path = chartPath()

  return <div className="min-h-screen bg-background text-foreground">
    <header className="topbar"><a className="qq-brand" href="#market"><img className="qq-logo-image" src={`${import.meta.env.BASE_URL}logo.webp`} alt="" aria-hidden="true"/><span>QQ TERMINAL</span></a><div className="top-context"><span className={liveFeed ? "feed-light live" : "feed-light"} />{liveFeed ? "LIVE BINANCE FEED" : "CONNECTING TO BINANCE"}</div><div className="top-account" id="account"><span>{accessToken ? authUserEmail || "Demo trader" : "PAPER MODE · $1M SIMULATED"}</span>{accessToken ? <Button size="sm" variant="outline" onClick={() => void signOut()}>Sign out</Button> : <><Button size="sm" variant="secondary" onClick={() => void continueAsDemo()}>Try demo</Button><Button size="sm" variant="outline" onClick={() => { setAuthMode("signIn"); setAuthOpen(true) }}>Sign in</Button><Button size="sm" onClick={() => { setAuthMode("signUp"); setAuthOpen(true) }}>Create account</Button></>}<Button size="sm" className="account-create" onClick={() => void createPaperAccount()}>{balances.length ? "Paper account" : "Create $1M account"}</Button></div></header>
    <aside className="dashboard-sidebar"><div className="sidebar-eyebrow">TRADING DESK</div><a className="sidebar-link active" href="#market"><LayoutDashboard/> Overview</a><a className="sidebar-link" href="#markets"><LineChart/> Live markets</a><a className="sidebar-link" href="#trades"><CandlestickChart/> Activity</a><a className="sidebar-link" href="#orders"><ListOrdered/> Place order</a><a className="sidebar-link" href="#account"><WalletCards/> Account</a><div className="sidebar-spacer"/><div className="sidebar-status"><span className={liveFeed ? "feed-light live" : "feed-light"}/>{liveFeed ? "BINANCE CONNECTED" : "RECONNECTING"}</div><a className="sidebar-link" href="#settings"><Settings2/> API settings</a></aside>
    <main className="workspace"><section className="market-strip">{markets.map(asset => <div className="index-cell" key={asset.symbol}><strong>{asset.symbol}&nbsp; <span className={asset.change >= 0 ? "positive" : "negative"}>{money(asset.price)}&nbsp; {asset.change >= 0 ? "+" : ""}{asset.change.toFixed(2)}%</span></strong><small>{liveFeed ? "LIVE SPOT · BINANCE" : "CONNECTING · BINANCE"}</small></div>)}</section>
      <div className="page-heading" id="market"><h1>Market overview <Badge variant="secondary" className="ml-2 align-middle text-[9px] uppercase tracking-wider">Paper trading</Badge></h1><div className="api-connect" id="settings"><Input aria-label="Backend API URL" placeholder="Backend API URL" value={apiBase} onChange={e => setApiBase(e.target.value)} className="h-9 bg-zinc-900 text-xs"/><Button size="sm" onClick={() => { const clean = apiBase.trim().replace(/\/$/, ""); setApiBase(clean); localStorage.setItem("qq-exchange-api-base", clean); setOrderStatus(clean ? "Connecting to paper-trading API…" : "Enter a backend API URL."); void refresh() }}>Connect API</Button></div></div>
      <div className="terminal-grid"><Card className="terminal-card watch-panel"><CardHeader className="card-heading flex-row items-center justify-between space-y-0"><CardTitle className="text-sm font-medium">Watchlist</CardTitle><Badge variant="outline" className="text-[9px] text-muted-foreground">{filtered.length} / 50</Badge></CardHeader><div className="watch-search"><div className="relative"><Search className="absolute left-2 top-2.5 size-3.5 text-muted-foreground"/><Input ref={instrumentSearchRef} value={query} onChange={e => setQuery(e.target.value)} placeholder="Search · / or Ctrl+K" className="h-8 pl-7 text-xs" aria-label="Search instruments"/></div></div>{filtered.map(item => <button type="button" key={item.symbol} className={`watch-entry text-left ${item.symbol === instrument.symbol ? "selected" : ""}`} onClick={() => { setPriceDirty(false); setInstrument(item) }}><span><span className="watch-symbol block">{item.symbol}</span><small>{item.name}</small></span><span className="watch-quote">{money(item.price)}<br/><small className={item.change >= 0 ? "positive" : "negative"}>{item.change > 0 ? "+" : ""}{item.change}%</small></span></button>)}</Card>
        <div className="center-stack"><Card className="terminal-card"><div className="chart-head"><div><div className="asset-title">{instrument.name}</div><div className="asset-sub">{instrument.symbol} · LIVE BINANCE SPOT</div></div><div className="last-quote">{money(instrument.price)}<div className={`last-change ${instrument.change >= 0 ? "positive" : "negative"}`}>{instrument.change > 0 ? "+" : ""}{instrument.change}% today</div></div></div><Separator/><div className="flex items-center justify-between px-3 py-2"><Tabs value={timeframe} onValueChange={setTimeframe}><TabsList className="h-7 rounded bg-transparent p-0"><TabsTrigger value="1D" className="h-7 px-2 text-[10px]">1D</TabsTrigger><TabsTrigger value="1W" className="h-7 px-2 text-[10px]">1W</TabsTrigger><TabsTrigger value="1M" className="h-7 px-2 text-[10px]">1M</TabsTrigger><TabsTrigger value="3M" className="h-7 px-2 text-[10px]">3M</TabsTrigger><TabsTrigger value="1Y" className="h-7 px-2 text-[10px]">1Y</TabsTrigger></TabsList></Tabs><Badge variant={connected ? "default" : "outline"} className="text-[8px] tracking-wide">{liveFeed ? "LIVE SPOT DATA" : "CONNECTING · BINANCE"}</Badge></div><div className="chart-box"><svg viewBox="0 0 700 240" preserveAspectRatio="none" role="img" aria-label={`${timeframe} Binance live market price chart`}><defs><linearGradient id="chartArea" x1="0" x2="0" y1="0" y2="1"><stop offset="0" stopColor="#387ed1" stopOpacity=".19"/><stop offset="1" stopColor="#387ed1" stopOpacity="0"/></linearGradient></defs><g stroke="#edf0f3" strokeWidth="1"><path d="M0 45H700M0 95H700M0 145H700M0 195H700"/></g>{path && <><path d={`${path} L690,240 L0,240 Z`} fill="url(#chartArea)"/><path d={path} fill="none" stroke="#d8fa3e" strokeWidth="2.3" vectorEffect="non-scaling-stroke"/></>}<path d="M0 116H700" stroke="#c9d3df" strokeDasharray="4 5"/></svg></div><div className="chart-times"><span>{timeframe === "1D" ? "24h ago" : timeframe + " ago"}</span><span>Historical</span><span>Historical</span><span>Historical</span><span>Now</span></div><Separator/><div className="stat-strip"><div><small>Open</small><b>{money(instrument.open)}</b></div><div><small>High</small><b>{money(instrument.high)}</b></div><div><small>Low</small><b>{money(instrument.low)}</b></div><div><small>Volume</small><b>{instrument.volume}</b></div></div></Card>
            <div className="lower-grid"><Card className="terminal-card"><CardHeader className="card-heading flex-row items-center justify-between space-y-0"><CardTitle className="flex items-center gap-2 text-xs"><BarChart3 className="size-3.5 text-primary"/>Live market depth</CardTitle><Button variant="ghost" size="icon" className="size-7" onClick={() => void refresh()} aria-label="Refresh data"><RefreshCw className="size-3.5"/></Button></CardHeader><div className="depth-columns"><div><h3>Sell orders</h3>{book?.asks?.slice(0,5).map((level,i)=><div className="depth-row" style={{ "--depth": `${82-i*14}%`, "--depth-color": "#df514c" } as CSSProperties} key={`a${i}`}><span className="negative">{money(level.price_ticks / 10000)}</span><span>{(level.quantity_atoms / 100000000).toFixed(5)}</span></div>)}</div><div><h3>Buy orders</h3>{book?.bids?.slice(0,5).map((level,i)=><div className="depth-row" style={{ "--depth": `${82-i*14}%`, "--depth-color": "#16a085" } as CSSProperties} key={`b${i}`}><span className="positive">{money(level.price_ticks / 10000)}</span><span>{(level.quantity_atoms / 100000000).toFixed(5)}</span></div>)}</div></div><div className="mid-price"><strong>{money(instrument.price)}</strong>{instrument.symbol + " · Binance live depth"}</div></Card>
            <Card className="terminal-card" id="trades"><CardHeader className="card-heading flex-row items-center justify-between space-y-0"><CardTitle className="flex items-center gap-2 text-xs"><Activity className="size-3.5 text-primary"/>Recent trades</CardTitle><Badge variant="outline" className="text-[8px]">{"BINANCE"}</Badge></CardHeader><table className="trade-table"><thead><tr><th>Instrument</th><th>Price</th><th>Qty</th></tr></thead><tbody>{trades.slice(0,6).map((trade,i)=><tr key={`${trade.symbol}-${i}`}><td>{trade.symbol}</td><td className={i % 2 ? "negative" : "positive"}>{money(trade.price_ticks / 10000)}</td><td>{(trade.quantity_atoms / 100000000).toFixed(5)}</td></tr>)}</tbody></table></Card></div>
        </div>
        <aside className="right-stack">{supabaseAuthConfigured && <Card className="terminal-card"><CardHeader className="card-heading"><CardTitle className="text-xs font-medium">Supabase account</CardTitle></CardHeader><CardContent className="space-y-2 p-3">{accessToken ? <><p className="text-xs text-muted-foreground">Signed in as {authUserEmail}</p><Button size="sm" variant="outline" className="w-full" onClick={() => void signOut()}>Sign out</Button></> : <><p className="text-xs text-muted-foreground">Sign in to save your paper account and trades.</p><Button size="sm" className="w-full" onClick={() => { setAuthMode("signIn"); setAuthOpen(true) }}>Sign in / create account</Button></>}</CardContent></Card>}{balances.length > 0 && <Card className="terminal-card"><CardHeader className="card-heading"><CardTitle className="text-xs font-medium">Paper balances</CardTitle></CardHeader><CardContent className="space-y-2 p-3">{balances.map(balance => <div key={balance.asset} className="flex justify-between text-xs"><span className="font-medium">{balance.asset}</span><span>{balance.asset === "USDT" ? (balance.available_atoms / 10_000).toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 }) : (balance.available_atoms / 100_000_000).toLocaleString("en-US", { maximumFractionDigits: 6 })} available</span></div>)}</CardContent></Card>}<Card className="terminal-card" id="orders"><CardHeader className="card-heading flex-row items-center justify-between space-y-0"><CardTitle className="text-sm font-medium">Place order</CardTitle><Badge variant="secondary" className="text-[9px]">PAPER</Badge></CardHeader><form className="ticket-content" onSubmit={submitOrder}><div className="side-toggle"><Button type="button" variant={side === "BUY" ? "default" : "outline"} className={side === "BUY" ? "bg-emerald-600 hover:bg-emerald-700" : ""} onClick={() => setSide("BUY")}><ArrowDown/> Buy</Button><Button type="button" variant={side === "SELL" ? "destructive" : "outline"} onClick={() => setSide("SELL")}><ArrowUp/> Sell</Button></div><div className="ticket-field"><label htmlFor="order-symbol">Instrument</label><Input id="order-symbol" value={instrument.symbol} readOnly className="h-9 bg-muted/40 text-xs"/></div><div className="ticket-field"><label htmlFor="price">Limit price (ticks)</label><Input id="price" type="number" min="1" step="1" value={price} onChange={e => { setPriceDirty(true); setPrice(e.target.value) }} required className="h-9 text-xs"/></div><div className="ticket-field"><label htmlFor="quantity">Quantity (atoms)</label><Input id="quantity" type="number" min="1" step="1" value={quantity} onChange={e => setQuantity(e.target.value)} required className="h-9 text-xs"/></div><div className="ticket-footer"><span>Order type</span><span className="font-medium">LIMIT · DAY</span></div><Button type="submit" className={`w-full ${side === "BUY" ? "bg-emerald-600 hover:bg-emerald-700" : ""}`}>{side === "BUY" ? "Buy" : "Sell"} {instrument.symbol} <ChevronDown className="size-3.5"/></Button><p className="order-status" role="status">{orderStatus}</p><p className="text-[9px] text-muted-foreground">{apiMessage}</p></form></Card>
          <Card className="terminal-card"><CardHeader className="card-heading"><CardTitle className="text-xs font-medium">Cancel open order</CardTitle></CardHeader><CardContent className="flex gap-2 p-3"><Input placeholder="Order ID" aria-label="Order ID" value={orderId} onChange={e => setOrderId(e.target.value)} className="h-8 text-xs"/><Button variant="outline" size="sm" onClick={() => void cancelOrder()}>Cancel</Button></CardContent><p className="order-status px-3 pb-2" role="status">{cancelStatus}</p></Card><p className="terminal-footer">QQ Exchange · Live public Binance Spot quotes, candles, depth and trade tape. Paper orders use simulated balances only; no real funds or Solana transactions.</p></aside>
      </div>
      <LiveIndices />
    </main>
    <Dialog open={authOpen} onOpenChange={setAuthOpen}><DialogContent className="auth-dialog"><DialogHeader><DialogTitle className="text-2xl font-black uppercase">{authMode === "signIn" ? "Welcome back" : "Create account"}</DialogTitle><DialogDescription>Create your account to open a one-million-USDT simulated trading wallet.</DialogDescription></DialogHeader><div className="grid gap-3"><Input type="email" autoComplete="email" placeholder="Email" aria-label="Account email" value={authEmail} onChange={e => setAuthEmail(e.target.value)}/><Input type="password" autoComplete={authMode === "signIn" ? "current-password" : "new-password"} minLength={8} placeholder="Password (8+ characters)" aria-label="Account password" value={authPassword} onChange={e => setAuthPassword(e.target.value)}/><Button onClick={() => void authenticate(authMode)}>{authMode === "signIn" ? "Sign in" : "Create account"}</Button><Button variant="secondary" onClick={() => void continueAsDemo()}>Continue as demo trader</Button><p className="text-xs text-muted-foreground" role="status">{apiMessage}</p><button className="auth-switch" onClick={() => setAuthMode(authMode === "signIn" ? "signUp" : "signIn")}>{authMode === "signIn" ? "New here? Create an account" : "Already registered? Sign in"}</button></div></DialogContent></Dialog>
  </div>
}
