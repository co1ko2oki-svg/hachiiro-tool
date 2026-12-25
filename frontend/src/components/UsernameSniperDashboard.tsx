import React, { useCallback, useEffect, useState } from 'react';
import {
  Activity,
  CheckCircle2,
  Crosshair,
  Loader2,
  Pause,
  Play,
  ShieldCheck,
  Square,
  Webhook,
} from 'lucide-react';
import { questApi } from '../services/api';
import { UsernameSniperSnapshot } from '../types';
import { useToast } from './Toast';
import { Checkbox, PageHeader, ProgressBar, StatusBadge, StatusDot } from './ui';

export const UsernameSniperDashboard: React.FC = () => {
  const { toast } = useToast();
  const [snap, setSnap] = useState<UsernameSniperSnapshot | null>(null);
  const [loading, setLoading] = useState(false);

  const [mode, setMode] = useState('4l');
  const [generation, setGeneration] = useState('random');
  const [concurrency, setConcurrency] = useState(250);
  const [delayMs, setDelayMs] = useState(1500);
  const [timeoutMs, setTimeoutMs] = useState(6000);
  const [maxRetries, setMaxRetries] = useState(5);
  const [skipChecked, setSkipChecked] = useState(true);
  const [rotating, setRotating] = useState(false);
  const [webhookUrl, setWebhookUrl] = useState(
    () => localStorage.getItem('hachiiro_username_webhook') || ''
  );
  const [customNames, setCustomNames] = useState('');
  const [proxiesText, setProxiesText] = useState('');

  const pollStatus = useCallback(async () => {
    try {
      const s = await questApi.getUsernameSniperStatus();
      setSnap(s);
    } catch {}
  }, []);

  useEffect(() => {
    pollStatus();
    const timer = setInterval(pollStatus, 1000);
    return () => clearInterval(timer);
  }, [pollStatus]);

  useEffect(() => {
    if (snap?.config) {
      setMode((prev) => prev || snap.config.mode);
      if (snap.config.webhookUrl && !webhookUrl) {
        setWebhookUrl(snap.config.webhookUrl);
      }
    }
  }, [snap?.config]);

  const handleStart = async (e: React.FormEvent) => {
    e.preventDefault();
    localStorage.setItem('hachiiro_username_webhook', webhookUrl.trim());
    setLoading(true);
    try {
      const s = await questApi.startUsernameSniper({
        mode,
        generation,
        concurrency,
        delayMs,
        timeoutMs,
        maxRetries,
        skipChecked,
        rotating,
        webhookUrl: webhookUrl.trim(),
        customNames: mode === 'list' ? customNames : undefined,
        proxiesText: proxiesText.trim() || undefined,
      });
      setSnap(s);
      toast.success(`Đã khởi động Username Sniper (${mode.toUpperCase()})`);
    } catch (err: any) {
      toast.error(err?.message || 'Không thể khởi động Username Sniper');
    } finally {
      setLoading(false);
    }
  };

  const handleStop = async () => {
    setLoading(true);
    try {
      const s = await questApi.stopUsernameSniper();
      setSnap(s);
      toast.info('Đã dừng Username Sniper');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể dừng');
    } finally {
      setLoading(false);
    }
  };

  const handlePause = async () => {
    try {
      const s = await questApi.pauseUsernameSniper();
      setSnap(s);
    } catch {}
  };

  const handleCheckProxies = async () => {
    try {
      const s = await questApi.checkUsernameProxies(proxiesText);
      setSnap(s);
      toast.info('Đang kiểm tra proxy sống qua API Discord...');
    } catch (err: any) {
      toast.error(err?.message || 'Lỗi check proxy');
    }
  };

  const st = snap?.stats;
  const total = st?.totalTargets || 0;
  const checked = st?.checked || 0;
  const pct = total > 0 ? Math.min(100, Math.round((checked / total) * 100)) : 0;

  return (
    <div className="space-y-5 max-w-6xl mx-auto">
      <PageHeader
        title="Username Sniper"
        description="Quét tên Discord khả dụng tốc độ cao (Port nguyên bản Go Engine), hỗ trợ danh sách Proxy HTTP/SOCKS và báo ngay về Discord Webhook."
        meta={
          <div className="flex flex-wrap items-center gap-3 font-mono text-xs">
            <span className="inline-flex items-center gap-1.5 text-slate-300">
              <StatusDot tone={snap?.running ? (st?.paused ? 'warn' : 'ok') : 'idle'} pulse={snap?.running && !st?.paused} />
              {snap?.running ? (st?.paused ? 'Tạm dừng' : `Đang săn · ${st?.rps || 0} req/s`) : 'Sẵn sàng'}
            </span>
            <StatusBadge tone="brand">Proxy: {snap?.proxyCount || 0}</StatusBadge>
            {(st?.available || 0) > 0 && <StatusBadge tone="ok">HIT: {st?.available}</StatusBadge>}
          </div>
        }
      />

      {snap?.lastError && (
        <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs font-mono text-rose-300">
          [ERR] {snap.lastError}
        </div>
      )}

      <div className="grid grid-cols-1 lg:grid-cols-12 gap-5">
        <form onSubmit={handleStart} className="lg:col-span-5 surface p-5 space-y-4">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="field-label text-xs">Chế độ săn (Set)</label>
              <select value={mode} onChange={(e) => setMode(e.target.value)} className="select text-xs font-mono">
                {(snap?.modes || [
                  { mode: '4l', title: '4 Letters' },
                  { mode: '3l', title: '3 Letters' },
                  { mode: '4c', title: '4 Characters' },
                  { mode: '3c', title: '3 Characters' },
                  { mode: '3n', title: '3 Numbers' },
                  { mode: '4n', title: '4 Numbers' },
                  { mode: '5n', title: '5 Numbers' },
                  { mode: 'semi3c', title: 'Semi 3c' },
                  { mode: 'semi3l', title: 'Semi 3l' },
                  { mode: 'list', title: 'Custom List' },
                ]).map((m) => (
                  <option key={m.mode} value={m.mode}>
                    {m.mode.toUpperCase()} — {m.title}
                  </option>
                ))}
              </select>
            </div>

            <div>
              <label className="field-label text-xs">Thứ tự quét</label>
              <select value={generation} onChange={(e) => setGeneration(e.target.value)} className="select text-xs">
                <option value="random">Ngẫu nhiên (Shuffle)</option>
                <option value="sequential">Tuần tự (A → Z)</option>
              </select>
            </div>
          </div>

          <div className="grid grid-cols-3 gap-2.5">
            <div>
              <label className="field-label text-xs">Luồng (Threads)</label>
              <input
                type="number"
                min={1}
                max={20000}
                value={concurrency}
                onChange={(e) => setConcurrency(Math.max(1, Number(e.target.value) || 100))}
                className="input font-mono text-xs"
              />
            </div>
            <div>
              <label className="field-label text-xs">Delay Direct (ms)</label>
              <input
                type="number"
                min={0}
                max={30000}
                value={delayMs}
                onChange={(e) => setDelayMs(Math.max(0, Number(e.target.value) || 0))}
                className="input font-mono text-xs"
              />
            </div>
            <div>
              <label className="field-label text-xs">Timeout (ms)</label>
              <input
                type="number"
                min={1000}
                max={60000}
                value={timeoutMs}
                onChange={(e) => setTimeoutMs(Math.max(1000, Number(e.target.value) || 6000))}
                className="input font-mono text-xs"
              />
            </div>
          </div>

          <div>
            <label className="field-label text-xs flex items-center gap-1.5">
              <Webhook className="w-3.5 h-3.5 text-emerald-400" />
              <span>Discord Webhook URL (Báo ngay khi tìm thấy tên trống)</span>
            </label>
            <input
              type="url"
              value={webhookUrl}
              onChange={(e) => setWebhookUrl(e.target.value)}
              placeholder="https://discord.com/api/webhooks/..."
              className="input font-mono text-xs"
            />
          </div>

          {mode === 'list' && (
            <div>
              <label className="field-label text-xs">Danh sách Username cần săn (mỗi dòng 1 tên)</label>
              <textarea
                rows={3}
                value={customNames}
                onChange={(e) => setCustomNames(e.target.value)}
                placeholder="abc&#10;hachiiro&#10;x.99"
                className="textarea font-mono text-xs"
              />
            </div>
          )}

          <div>
            <div className="flex items-center justify-between mb-1">
              <label className="text-xs font-semibold text-slate-200">Proxy Pool (tùy chọn — bỏ trống = Direct)</label>
              <button
                type="button"
                onClick={handleCheckProxies}
                disabled={snap?.proxyChecking}
                className="text-[11px] font-mono text-cyan-400 hover:text-cyan-300 inline-flex items-center gap-1 cursor-pointer"
              >
                {snap?.proxyChecking ? <Loader2 className="w-3 h-3 animate-spin" /> : <ShieldCheck className="w-3 h-3" />}
                <span>Check Proxy</span>
              </button>
            </div>
            <textarea
              rows={3}
              value={proxiesText}
              onChange={(e) => setProxiesText(e.target.value)}
              placeholder="http://user:pass@ip:port hoặc ip:port (để trống nếu dùng file data/username_sniper/proxies.txt)"
              className="textarea font-mono text-xs"
            />
          </div>

          <div className="flex flex-wrap items-center gap-4">
            <Checkbox checked={skipChecked} onChange={setSkipChecked} label="Bỏ qua tên đã check" />
            <Checkbox checked={rotating} onChange={setRotating} label="Rotating Proxy" />
          </div>

          {snap?.proxyChecking && snap.proxyCheck && (
            <div className="p-2.5 rounded-lg bg-canvas border border-line text-[11px] font-mono text-slate-300 flex items-center justify-between">
              <span>Check Proxy: {snap.proxyCheck.done}/{snap.proxyCheck.total}</span>
              <span className="text-emerald-400">Live: {snap.proxyCheck.live} · 429: {snap.proxyCheck.rateLimited} · Dead: {snap.proxyCheck.dead}</span>
            </div>
          )}

          <div className="flex items-center gap-2 pt-1">
            {snap?.running ? (
              <>
                <button type="button" onClick={handlePause} className="btn-secondary flex-1">
                  {st?.paused ? <Play className="w-3.5 h-3.5" /> : <Pause className="w-3.5 h-3.5" />}
                  <span>{st?.paused ? 'Tiếp tục' : 'Tạm dừng'}</span>
                </button>
                <button type="button" onClick={handleStop} disabled={loading} className="btn-danger flex-1">
                  <Square className="w-3.5 h-3.5 fill-current" />
                  <span>Dừng</span>
                </button>
              </>
            ) : (
              <button type="submit" disabled={loading} className="btn-primary w-full">
                {loading ? <Loader2 className="w-4 h-4 animate-spin" /> : <Crosshair className="w-4 h-4" />}
                <span>Bắt đầu Sniper</span>
              </button>
            )}
          </div>
        </form>

        <div className="lg:col-span-7 space-y-4">
          {/* Telemetry Metrics */}
          <div className="surface p-4 space-y-3">
            <div className="flex items-center justify-between text-xs font-mono">
              <span className="text-slate-300 flex items-center gap-1.5">
                <Activity className="w-3.5 h-3.5 text-emerald-400" />
                <span>Tiến độ: {checked.toLocaleString()} / {total.toLocaleString()} ({pct}%)</span>
              </span>
              <span className="text-cyan-400">Peak: {st?.peakRps || 0} req/s · Avg: {(st?.avgRps || 0).toFixed(1)}/s</span>
            </div>
            <ProgressBar value={pct} tone="brand" />

            <div className="grid grid-cols-4 gap-2 pt-1 font-mono text-center">
              <div className="p-2.5 rounded-lg bg-canvas border border-line">
                <div className="text-[10px] text-slate-400 uppercase">Checked</div>
                <div className="text-sm font-bold text-white">{checked}</div>
              </div>
              <div className="p-2.5 rounded-lg bg-canvas border border-line">
                <div className="text-[10px] text-slate-400 uppercase">Available</div>
                <div className="text-sm font-bold text-emerald-400">{st?.available || 0}</div>
              </div>
              <div className="p-2.5 rounded-lg bg-canvas border border-line">
                <div className="text-[10px] text-slate-400 uppercase">429 RL</div>
                <div className="text-sm font-bold text-amber-400">{st?.rateLimits || 0}</div>
              </div>
              <div className="p-2.5 rounded-lg bg-canvas border border-line">
                <div className="text-[10px] text-slate-400 uppercase">Workers</div>
                <div className="text-sm font-bold text-cyan-400">{st?.active || 0}/{st?.target || concurrency}</div>
              </div>
            </div>
          </div>

          {/* Hits & Recent Checks */}
          <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div className="surface p-4 space-y-2.5">
              <h2 className="text-xs font-mono uppercase tracking-wider text-emerald-400 flex items-center gap-1.5">
                <CheckCircle2 className="w-3.5 h-3.5" />
                <span>Username Khả Dụng ({st?.recentHits?.length || 0})</span>
              </h2>
              <div className="max-h-[240px] overflow-y-auto divide-y divide-line font-mono text-xs">
                {!st?.recentHits?.length ? (
                  <p className="text-slate-500 py-8 text-center">Chưa có username nào khả dụng.</p>
                ) : (
                  st.recentHits.map((h, i) => (
                    <div key={`${h.name}-${i}`} className="py-1.5 flex items-center justify-between">
                      <span className="text-emerald-300 font-semibold">{h.name}</span>
                      <span className="text-[11px] text-slate-500">{h.tag} · {h.time}</span>
                    </div>
                  ))
                )}
              </div>
            </div>

            <div className="surface p-4 space-y-2.5">
              <h2 className="text-xs font-mono uppercase tracking-wider text-slate-400">
                Kiểm tra gần nhất
              </h2>
              <div className="max-h-[240px] overflow-y-auto divide-y divide-line font-mono text-xs">
                {!st?.recentChecks?.length ? (
                  <p className="text-slate-500 py-8 text-center">Đang chờ dữ liệu quét...</p>
                ) : (
                  st.recentChecks.slice().reverse().map((c, i) => (
                    <div key={`${c.name}-${i}`} className="py-1.5 flex items-center justify-between">
                      <span className="text-slate-200">{c.name}</span>
                      <span
                        className={
                          c.status === 'available'
                            ? 'text-emerald-400'
                            : c.status === 'invalid'
                            ? 'text-amber-400'
                            : 'text-slate-500'
                        }
                      >
                        {c.status}
                      </span>
                    </div>
                  ))
                )}
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
};
