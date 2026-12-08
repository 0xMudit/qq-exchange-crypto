import { useEffect, useMemo, useState, type CSSProperties, type FormEvent } from "react"
import { Activity, ArrowDown, ArrowUp, BarChart3, ChevronDown, RefreshCw, Search } from "lucide-react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Separator } from "@/components/ui/separator"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { supabaseAuthConfigured, supabaseClient } from "@/lib/supabase"

type Instrument = { symbol: string; name: string; price: number; change: number; open: number; high: number; low: number; volume: string }
const instruments: Instrument[] = [
  { symbol: "BTC-USDT", name: "Bitcoin / Tether", price: 67482.1, change: 1.28, open: 66630.24, high: 68104.82, low: 66201.1, volume: "2.84B" },
  { symbol: "ETH-USDT", name: "Ethereum / Tether", price: 3521.6, change: -0.18, open: 3530.2, high: 3598.4, low: 3472.35, volume: "1.12B" },
  { symbol: "SOL-USDT", name: "Solana / Tether", price: 148.32, change: 3.74, open: 142.97, high: 150.62, low: 141.2, volume: "628.5M" },
  { symbol: "XRP-USDT", name: "XRP / Tether", price: 0.6248, change: 0.62, open: 0.6209, high: 0.6317, low: 0.6151, volume: "304.8M" },
]
const money = (n: number) => n.toLocaleString("en-US", { minimumFractionDigits: n < 1 ? 4 : 2, maximumFractionDigits: n < 1 ? 4 : 2 })

export default function App() {
  const [markets, setMarkets] = useState(instruments)
  const [instrument, setInstrument] = useState(instruments[2])
  const [query, setQuery] = useState("")
  const [timeframe, setTimeframe] = useState("1D")
  const [apiBase, setApiBase] = useState(() => localStorage.getItem("qq-exchange-api-base") || "")
  const [liveFeed, setLiveFeed] = useState(false)
  const [apiKey, setApiKey] = useState(() => localStorage.getItem("qq-exchange-paper-key") || "")
  const [accessToken, setAccessToken] = useState("")
  const [authEmail, setAuthEmail] = useState("")
  const [authPassword, setAuthPassword] = useState("")
  const [authUserEmail, setAuthUserEmail] = useState("")
  const [progress, setProgress] = useState<{ xp: number; level: number; badges: string[] } | null>(null)
  const [balances, setBalances] = useState<{ asset: string; available_atoms: number; reserved_atoms: number }[]>([])
  const [side, setSide] = useState<"BUY" | "SELL">("BUY")
  const [price, setPrice] = useState(String(Math.round(instruments[2].price * 10_000)))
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
  useEffect(() => { if (!priceDirty) setPrice(String(Math.round(instrument.price * 10_000))) }, [instrument, priceDirty])
  useEffect(() => {
    if (!supabaseClient) return
    let active = true
    void supabaseClient.auth.getSession().then(({ data }) => {
      if (!active) return
      setAccessToken(data.session?.access_token ?? "")
      setAuthUserEmail(data.session?.user.email ?? "")
    })
    const { data: { subscription } } = supabaseClient.auth.onAuthStateChange((_event, session) => {
      setAccessToken(session?.access_token ?? "")
      setAuthUserEmail(session?.user.email ?? "")
      if (!session) setProgress(null)
    })
    return () => { active = false; subscription.unsubscribe() }
  }, [])
  useEffect(() => {
    let socket: WebSocket | undefined
    let reconnectTimer = 0
    let attempt = 0
    let closed = false
    const marketNames: Record<string, string> = { BTCUSDT: "BTC-USDT", ETHUSDT: "ETH-USDT", SOLUSDT: "SOL-USDT", XRPUSDT: "XRP-USDT" }
    const connect = () => {
      socket = new WebSocket("wss://stream.binance.com:9443/stream?streams=btcusdt@ticker/ethusdt@ticker/solusdt@ticker/xrpusdt@ticker")
      socket.onopen = () => { attempt = 0; setLiveFeed(true) }
      socket.onmessage = event => {
        try {
          const message = JSON.parse(String(event.data))
          const ticker = message.data
          const symbol = marketNames[String(ticker?.s || "").toUpperCase()]
          if (!symbol) return
          const next = { symbol, price: Number(ticker.c), change: Number(ticker.P), open: Number(ticker.o), high: Number(ticker.h), low: Number(ticker.l), volume: Number(ticker.q).toLocaleString("en-US", { notation: "compact", maximumFractionDigits: 1 }) }
          if (!Number.isFinite(next.price)) return
          setMarkets(current => current.map(item => item.symbol === symbol ? { ...item, ...next } : item))
          setInstrument(current => current.symbol === symbol ? { ...current, ...next } : current)
        } catch { /* Ignore malformed or partial provider frames. */ }
      }
      socket.onerror = () => socket?.close()
      socket.onclose = () => {
        setLiveFeed(false)
        if (closed) return
        attempt += 1
        reconnectTimer = window.setTimeout(connect, Math.min(30_000, 1000 * 2 ** Math.min(attempt, 5)) + Math.random() * 800)
      }
    }
    connect()
    return () => { closed = true; window.clearTimeout(reconnectTimer); socket?.close() }
  }, [])

  function chartPath(seed: number) {
    const points: [number, number][] = []; let value = 120
    for (let i = 0; i < 70; i++) { value += Math.sin(i * 12.9 + seed) * 5.4 + Math.sin(i * .33 + seed) * 2.5 + Math.sin(i * .11 + seed) * 2.8 + .15; points.push([i * 10, value]) }
    const lo = Math.min(...points.map(p => p[1])) - 5, hi = Math.max(...points.map(p => p[1])) + 5
    return points.map(([x, y], i) => `${i ? "L" : "M"}${x.toFixed(1)},${(220 - (y - lo) / (hi - lo) * 195).toFixed(1)}`).join(" ")
  }
  function sampleRows() {
    const step = instrument.price < 1 ? .0002 : instrument.price * .00018
    const levels = (direction: number) => Array.from({ length: 5 }, (_, i) => ({ price_ticks: Math.round((instrument.price + direction * step * (i + 1)) * 10000), quantity_atoms: (i + 2) * 2, orders: i + 1 }))
    setBook({ asks: levels(1), bids: levels(-1) })
    setTrades(Array.from({ length: 5 }, (_, i) => ({ symbol: instrument.symbol, price_ticks: Math.round(instrument.price * (1 + (i - 2) * .00012) * 10000), quantity_atoms: (i + 1) * 3 })))
  }
  async function refresh() {
    const base = apiBase.trim().replace(/\/$/, "")
    if (!base) { setConnected(false); setApiMessage("Sample prices and book · API not connected"); sampleRows(); return }
    try {
      const symbol = encodeURIComponent(instrument.symbol)
      const [br, tr] = await Promise.all([fetch(`${base}/api/book?symbol=${symbol}`), fetch(`${base}/api/trades?symbol=${symbol}`)])
      if (!br.ok || !tr.ok) throw new Error(`API returned ${br.status}/${tr.status}`)
      const nextBook = await br.json(); const nextTrades = await tr.json()
      setBook(nextBook); setTrades(nextTrades); setConnected(true); setApiMessage("Connected to paper-trading API")
    } catch (error) { setConnected(false); setApiMessage(`API unavailable · ${String(error)}`); sampleRows() }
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
    else setApiMessage(mode === "signUp" ? "Account created. Create your 1,000,000 USDT paper account." : "Signed in. Create or load your paper account.")
  }
  async function signOut() { if (supabaseClient) await supabaseClient.auth.signOut(); setAccessToken(""); setAuthUserEmail(""); setProgress(null); setApiMessage("Signed out.") }
  const path = chartPath(markets.findIndex(item => item.symbol === instrument.symbol) + timeframe.length)

  return <div className="min-h-screen bg-background text-foreground">
    <header className="topbar"><a className="qq-brand" href="#market"><span className="qq-logo">QQ</span> exchange</a><nav className="topnav"><a className="active" href="#market">Market</a><a href="#orders">Orders</a><a href="#trades">Trade book</a></nav><div className="top-account"><span>{accessToken ? `${authUserEmail} · Level ${progress?.level ?? 1}` : apiKey ? `Level ${progress?.level ?? 1} · ${progress?.xp ?? 0} XP` : "Paper account"}</span><Button size="sm" onClick={() => void createPaperAccount()}>{apiKey ? "Paper account" : "Create paper account"}</Button><span className="account-avatar">MD</span></div></header>
    <main className="workspace"><section className="market-strip">{markets.map(asset => <div className="index-cell" key={asset.symbol}><strong>{asset.symbol}&nbsp; <span className={asset.change >= 0 ? "positive" : "negative"}>{money(asset.price)}&nbsp; {asset.change >= 0 ? "+" : ""}{asset.change.toFixed(2)}%</span></strong><small>{liveFeed ? "LIVE SPOT · BINANCE" : "SAMPLE · FEED OFFLINE"}</small></div>)}</section>
      <div className="page-heading" id="market"><h1>Market overview <Badge variant="secondary" className="ml-2 align-middle text-[9px] uppercase tracking-wider">Paper trading</Badge></h1><div className="api-connect"><Input aria-label="Backend API URL" placeholder="Backend API URL" value={apiBase} onChange={e => setApiBase(e.target.value)} className="h-9 bg-zinc-900 text-xs"/><Button size="sm" onClick={() => { const clean = apiBase.trim().replace(/\/$/, ""); setApiBase(clean); localStorage.setItem("qq-exchange-api-base", clean); setOrderStatus(clean ? "Connecting to paper-trading API…" : "Enter a backend API URL."); void refresh() }}>Connect API</Button></div></div>
      <div className="terminal-grid"><Card className="terminal-card watch-panel"><CardHeader className="card-heading flex-row items-center justify-between space-y-0"><CardTitle className="text-sm font-medium">Watchlist</CardTitle><Badge variant="outline" className="text-[9px] text-muted-foreground">{filtered.length} / 50</Badge></CardHeader><div className="watch-search"><div className="relative"><Search className="absolute left-2 top-2.5 size-3.5 text-muted-foreground"/><Input value={query} onChange={e => setQuery(e.target.value)} placeholder="Search symbol" className="h-8 pl-7 text-xs" aria-label="Search instruments"/></div></div>{filtered.map(item => <button type="button" key={item.symbol} className={`watch-entry text-left ${item.symbol === instrument.symbol ? "selected" : ""}`} onClick={() => { setPriceDirty(false); setInstrument(item) }}><span><span className="watch-symbol block">{item.symbol}</span><small>{item.name}</small></span><span className="watch-quote">{money(item.price)}<br/><small className={item.change >= 0 ? "positive" : "negative"}>{item.change > 0 ? "+" : ""}{item.change}%</small></span></button>)}</Card>
        <div className="center-stack"><Card className="terminal-card"><div className="chart-head"><div><div className="asset-title">{instrument.name}</div><div className="asset-sub">{instrument.symbol} · Crypto</div></div><div className="last-quote">{money(instrument.price)}<div className={`last-change ${instrument.change >= 0 ? "positive" : "negative"}`}>{instrument.change > 0 ? "+" : ""}{instrument.change}% today</div></div></div><Separator/><div className="flex items-center justify-between px-3 py-2"><Tabs value={timeframe} onValueChange={setTimeframe}><TabsList className="h-7 rounded bg-transparent p-0"><TabsTrigger value="1D" className="h-7 px-2 text-[10px]">1D</TabsTrigger><TabsTrigger value="1W" className="h-7 px-2 text-[10px]">1W</TabsTrigger><TabsTrigger value="1M" className="h-7 px-2 text-[10px]">1M</TabsTrigger><TabsTrigger value="3M" className="h-7 px-2 text-[10px]">3M</TabsTrigger><TabsTrigger value="1Y" className="h-7 px-2 text-[10px]">1Y</TabsTrigger></TabsList></Tabs><Badge variant={connected ? "default" : "outline"} className="text-[8px] tracking-wide">{liveFeed ? "LIVE SPOT DATA" : "SAMPLE · FEED OFFLINE"}</Badge></div><div className="chart-box"><svg viewBox="0 0 700 240" preserveAspectRatio="none" role="img" aria-label={`${timeframe} illustrative price chart`}><defs><linearGradient id="chartArea" x1="0" x2="0" y1="0" y2="1"><stop offset="0" stopColor="#387ed1" stopOpacity=".19"/><stop offset="1" stopColor="#387ed1" stopOpacity="0"/></linearGradient></defs><g stroke="#edf0f3" strokeWidth="1"><path d="M0 45H700M0 95H700M0 145H700M0 195H700"/></g><path d={`${path} L690,240 L0,240 Z`} fill="url(#chartArea)"/><path d={path} fill="none" stroke="#387ed1" strokeWidth="2.3" vectorEffect="non-scaling-stroke"/><path d="M0 116H700" stroke="#c9d3df" strokeDasharray="4 5"/></svg></div><div className="chart-times"><span>09:00</span><span>11:00</span><span>13:00</span><span>15:00</span><span>17:00</span></div><Separator/><div className="stat-strip"><div><small>Open</small><b>{money(instrument.open)}</b></div><div><small>High</small><b>{money(instrument.high)}</b></div><div><small>Low</small><b>{money(instrument.low)}</b></div><div><small>Volume</small><b>{instrument.volume}</b></div></div></Card>
            <div className="lower-grid"><Card className="terminal-card"><CardHeader className="card-heading flex-row items-center justify-between space-y-0"><CardTitle className="flex items-center gap-2 text-xs"><BarChart3 className="size-3.5 text-primary"/>Market depth</CardTitle><Button variant="ghost" size="icon" className="size-7" onClick={() => void refresh()} aria-label="Refresh data"><RefreshCw className="size-3.5"/></Button></CardHeader><div className="depth-columns"><div><h3>Sell orders</h3>{book?.asks?.slice(0,5).map((level,i)=><div className="depth-row" style={{ "--depth": `${82-i*14}%`, "--depth-color": "#df514c" } as CSSProperties} key={`a${i}`}><span className="negative">{money(level.price_ticks / 10000)}</span><span>{level.quantity_atoms}</span></div>)}</div><div><h3>Buy orders</h3>{book?.bids?.slice(0,5).map((level,i)=><div className="depth-row" style={{ "--depth": `${82-i*14}%`, "--depth-color": "#16a085" } as CSSProperties} key={`b${i}`}><span className="positive">{money(level.price_ticks / 10000)}</span><span>{level.quantity_atoms}</span></div>)}</div></div><div className="mid-price"><strong>{money(instrument.price)}</strong>{connected ? `${instrument.symbol} · live paper book` : "Sample book · illustrative data"}</div></Card>
            <Card className="terminal-card" id="trades"><CardHeader className="card-heading flex-row items-center justify-between space-y-0"><CardTitle className="flex items-center gap-2 text-xs"><Activity className="size-3.5 text-primary"/>Recent trades</CardTitle><Badge variant="outline" className="text-[8px]">{connected ? "PAPER" : "DEMO"}</Badge></CardHeader><table className="trade-table"><thead><tr><th>Instrument</th><th>Price</th><th>Qty</th></tr></thead><tbody>{trades.slice(0,6).map((trade,i)=><tr key={`${trade.symbol}-${i}`}><td>{trade.symbol}</td><td className={i % 2 ? "negative" : "positive"}>{money(trade.price_ticks / 10000)}</td><td>{trade.quantity_atoms}</td></tr>)}</tbody></table></Card></div>
        </div>
        <aside className="right-stack">{supabaseAuthConfigured && <Card className="terminal-card"><CardHeader className="card-heading"><CardTitle className="text-xs font-medium">Supabase account</CardTitle></CardHeader><CardContent className="space-y-2 p-3">{accessToken ? <><p className="text-xs text-muted-foreground">Signed in as {authUserEmail}</p><Button size="sm" variant="outline" className="w-full" onClick={() => void signOut()}>Sign out</Button></> : <><Input type="email" autoComplete="email" placeholder="Email" aria-label="Account email" value={authEmail} onChange={e => setAuthEmail(e.target.value)} className="h-8 text-xs"/><Input type="password" autoComplete="current-password" minLength={8} placeholder="Password (8+ characters)" aria-label="Account password" value={authPassword} onChange={e => setAuthPassword(e.target.value)} className="h-8 text-xs"/><div className="grid grid-cols-2 gap-2"><Button size="sm" variant="outline" onClick={() => void authenticate("signIn")}>Sign in</Button><Button size="sm" onClick={() => void authenticate("signUp")}>Sign up</Button></div><p className="text-[10px] text-muted-foreground">Email confirmation follows your Supabase Auth settings.</p></>}</CardContent></Card>}{balances.length > 0 && <Card className="terminal-card"><CardHeader className="card-heading"><CardTitle className="text-xs font-medium">Paper balances</CardTitle></CardHeader><CardContent className="space-y-2 p-3">{balances.map(balance => <div key={balance.asset} className="flex justify-between text-xs"><span className="font-medium">{balance.asset}</span><span>{balance.asset === "USDT" ? (balance.available_atoms / 10_000).toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 }) : (balance.available_atoms / 100_000_000).toLocaleString("en-US", { maximumFractionDigits: 6 })} available</span></div>)}</CardContent></Card>}<Card className="terminal-card" id="orders"><CardHeader className="card-heading flex-row items-center justify-between space-y-0"><CardTitle className="text-sm font-medium">Place order</CardTitle><Badge variant="secondary" className="text-[9px]">PAPER</Badge></CardHeader><form className="ticket-content" onSubmit={submitOrder}><div className="side-toggle"><Button type="button" variant={side === "BUY" ? "default" : "outline"} className={side === "BUY" ? "bg-emerald-600 hover:bg-emerald-700" : ""} onClick={() => setSide("BUY")}><ArrowDown/> Buy</Button><Button type="button" variant={side === "SELL" ? "destructive" : "outline"} onClick={() => setSide("SELL")}><ArrowUp/> Sell</Button></div><div className="ticket-field"><label htmlFor="order-symbol">Instrument</label><Input id="order-symbol" value={instrument.symbol} readOnly className="h-9 bg-muted/40 text-xs"/></div><div className="ticket-field"><label htmlFor="price">Limit price (ticks)</label><Input id="price" type="number" min="1" step="1" value={price} onChange={e => { setPriceDirty(true); setPrice(e.target.value) }} required className="h-9 text-xs"/></div><div className="ticket-field"><label htmlFor="quantity">Quantity (atoms)</label><Input id="quantity" type="number" min="1" step="1" value={quantity} onChange={e => setQuantity(e.target.value)} required className="h-9 text-xs"/></div><div className="ticket-footer"><span>Order type</span><span className="font-medium">LIMIT · DAY</span></div><Button type="submit" className={`w-full ${side === "BUY" ? "bg-emerald-600 hover:bg-emerald-700" : ""}`}>{side === "BUY" ? "Buy" : "Sell"} {instrument.symbol} <ChevronDown className="size-3.5"/></Button><p className="order-status" role="status">{orderStatus}</p><p className="text-[9px] text-muted-foreground">{apiMessage}</p></form></Card>
          <Card className="terminal-card"><CardHeader className="card-heading"><CardTitle className="text-xs font-medium">Cancel open order</CardTitle></CardHeader><CardContent className="flex gap-2 p-3"><Input placeholder="Order ID" aria-label="Order ID" value={orderId} onChange={e => setOrderId(e.target.value)} className="h-8 text-xs"/><Button variant="outline" size="sm" onClick={() => void cancelOrder()}>Cancel</Button></CardContent><p className="order-status px-3 pb-2" role="status">{cancelStatus}</p></Card><p className="terminal-footer">QQ Exchange · SOL-USDT and the watchlist use live public Binance Spot prices. The chart path, book, and trades are illustrative until a paper API is connected. Orders are simulated only; no real funds or Solana transactions are used.</p></aside>
      </div>
    </main>
  </div>
}
