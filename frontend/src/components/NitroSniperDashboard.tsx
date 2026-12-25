import React, { useCallback, useEffect, useState } from 'react';
import { Gift, Loader2, Play, Sparkles, Square, Webhook } from 'lucide-react';
import { questApi } from '../services/api';
import { AuthUser, NitroSniperStatus } from '../types';
import { useToast } from './Toast';
import { PageHeader, StatusBadge, StatusDot } from './ui';

interface NitroSniperDashboardProps {
  user: AuthUser | null;
  token: string;
}

export const NitroSniperDashboard: React.FC<NitroSniperDashboardProps> = ({ user, token }) => {
  const { toast } = useToast();
  const activeToken = token || user?.tokens?.questToken || '';

  const [claimToken, setClaimToken] = useState(activeToken);
  const [listenTokensText, setListenTokensText] = useState('');
  const [webhookUrl, setWebhookUrl] = useState(
    () => localStorage.getItem('hachiiro_sniper_webhook') || ''
  );
  const [status, setStatus] = useState<NitroSniperStatus | null>(null);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    if (activeToken && !claimToken) {
      setClaimToken(activeToken);
    }
  }, [activeToken, claimToken]);

  const pollStatus = useCallback(async () => {
    try {
      const st = await questApi.getNitroSniperStatus();
      setStatus(st);
    } catch {}
  }, []);

  useEffect(() => {
    pollStatus();
    const timer = setInterval(pollStatus, 1500);
    return () => clearInterval(timer);
  }, [pollStatus]);

  const handleStart = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!claimToken.trim()) {
      toast.warning('Vui lòng nhập Token tài khoản chính');
      return;
    }
    const cleanWebhook = webhookUrl.trim();
    localStorage.setItem('hachiiro_sniper_webhook', cleanWebhook);

    const listenTokens = listenTokensText
      .split(/\r?\n/)
      .map((l) => l.trim())
      .filter(Boolean);

    setLoading(true);
    try {
      const st = await questApi.startNitroSniper({
        claimToken: claimToken.trim(),
        listenTokens,
        webhookUrl: cleanWebhook,
      });
      setStatus(st);
      toast.success(`Đã bật Nitro & Decor Auto-Sniper (${st.activeClients} acc)`);
    } catch (err: any) {
      toast.error(err?.message || 'Không thể bật Sniper');
    } finally {
      setLoading(false);
    }
  };

  const handleStop = async () => {
    setLoading(true);
    try {
      const st = await questApi.stopNitroSniper();
      setStatus(st);
      toast.info('Đã dừng Nitro & Decor Sniper');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể dừng');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="space-y-6 max-w-5xl mx-auto">
      <PageHeader
        title="Nitro & Decor Auto-Sniper"
        description="Quét liên tục toàn bộ server & tài khoản: tự động nhận Discord Nitro Gift + Discord Decor/Quest ngay khi phát hiện và gửi log về Webhook."
        meta={
          <div className="flex flex-wrap items-center gap-2.5 text-xs font-mono">
            <span className="inline-flex items-center gap-1.5 text-slate-300">
              <StatusDot tone={status?.running ? 'ok' : 'idle'} pulse={status?.running} />
              {status?.running
                ? `Đang quét ${status.serversScanned || 0} server (${status.activeClients} acc)`
                : 'Đang tắt'}
            </span>
            {status?.lastScanAt && (
              <StatusBadge tone="brand">Scan gần nhất: {status.lastScanAt}</StatusBadge>
            )}
          </div>
        }
      />

      <div className="grid grid-cols-1 lg:grid-cols-12 gap-5">
        <form onSubmit={handleStart} className="lg:col-span-5 surface p-5 space-y-4">
          <div>
            <label htmlFor="sniper-webhook" className="field-label text-xs flex items-center gap-1.5">
              <Webhook className="w-3.5 h-3.5 text-cyan-400" />
              <span>Discord Webhook URL (Nhận báo Nitro &amp; Decor)</span>
            </label>
            <input
              id="sniper-webhook"
              type="url"
              value={webhookUrl}
              onChange={(e) => setWebhookUrl(e.target.value)}
              placeholder="https://discord.com/api/webhooks/..."
              className="input font-mono text-xs"
            />
          </div>

          <div>
            <label htmlFor="sniper-claim-tok" className="field-label text-xs">
              Token nhận Nitro &amp; Decor (Claimer Token)
            </label>
            <input
              id="sniper-claim-tok"
              type="password"
              value={claimToken}
              onChange={(e) => setClaimToken(e.target.value)}
              placeholder="Token tài khoản nhận Nitro & Decor..."
              className="input font-mono text-xs"
            />
          </div>

          <div>
            <label htmlFor="sniper-alt-toks" className="field-label text-xs">
              Token phụ quét thêm server (mỗi dòng 1 token, tùy chọn)
            </label>
            <textarea
              id="sniper-alt-toks"
              rows={4}
              value={listenTokensText}
              onChange={(e) => setListenTokensText(e.target.value)}
              placeholder="Dán thêm token acc phụ để quét liên tục nhiều server cùng lúc..."
              className="input h-auto py-2.5 font-mono text-xs resize-y"
            />
          </div>

          <div className="grid grid-cols-4 gap-2 text-center p-3 rounded-lg bg-canvas border border-line font-mono">
            <div>
              <p className="text-[10px] text-slate-400">TIN QUÉT</p>
              <p className="text-sm font-bold text-white">{status?.messagesScanned || 0}</p>
            </div>
            <div>
              <p className="text-[10px] text-slate-400">PHÁT HIỆN</p>
              <p className="text-sm font-bold text-amber-300">{status?.codesDetected || 0}</p>
            </div>
            <div>
              <p className="text-[10px] text-slate-400">NITRO CLAIM</p>
              <p className="text-sm font-bold text-emerald-400">{status?.claimedCount || 0}</p>
            </div>
            <div>
              <p className="text-[10px] text-slate-400">DECOR CLAIM</p>
              <p className="text-sm font-bold text-cyan-400">{status?.decorClaimed || 0}</p>
            </div>
          </div>

          {status?.running ? (
            <button
              type="button"
              onClick={handleStop}
              disabled={loading}
              className="btn-danger w-full justify-center"
            >
              <Square className="w-3.5 h-3.5 fill-current" />
              <span>Dừng Auto-Sniper</span>
            </button>
          ) : (
            <button
              type="submit"
              disabled={loading || !claimToken.trim()}
              className="btn-primary w-full justify-center"
            >
              {loading ? <Loader2 className="w-4 h-4 animate-spin" /> : <Play className="w-3.5 h-3.5 fill-current" />}
              <span>Bật Nitro &amp; Decor Sniper</span>
            </button>
          )}
        </form>

        <div className="lg:col-span-7 surface p-5 space-y-3">
          <h2 className="text-sm font-semibold text-white flex items-center gap-2">
            <Gift className="w-4 h-4 text-emerald-400" />
            <span>Nhật ký Nitro &amp; Decor Auto-Claim</span>
          </h2>

          {!status?.history?.length ? (
            <div className="text-xs text-slate-400 py-14 text-center space-y-2">
              <Sparkles className="w-6 h-6 mx-auto text-slate-600" />
              <p>Đang chờ tín hiệu Nitro Gift hoặc Decor drop từ các server...</p>
            </div>
          ) : (
            <div className="divide-y divide-line max-h-[380px] overflow-y-auto">
              {status.history.map((h, i) => (
                <div key={`${h.code}-${i}`} className="py-2.5 flex items-center justify-between gap-3 text-xs">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <span
                        className={`px-1.5 py-0.5 rounded text-[10px] font-mono uppercase ${
                          h.category === 'decor'
                            ? 'bg-cyan-500/15 text-cyan-300 border border-cyan-500/30'
                            : 'bg-emerald-500/15 text-emerald-300 border border-emerald-500/30'
                        }`}
                      >
                        {h.category || 'nitro'}
                      </span>
                      <p className="font-mono font-semibold text-white truncate">
                        {h.code} {h.latencyMs > 0 && <span className="text-slate-400 font-normal">({h.latencyMs}ms)</span>}
                      </p>
                    </div>
                    <p className="text-[11px] text-slate-400 truncate mt-0.5">
                      {h.timestamp} · {h.author} · {h.message}
                    </p>
                  </div>
                  <span
                    className={`px-2 py-0.5 rounded font-mono text-[11px] shrink-0 ${
                      h.status === 'claimed'
                        ? 'bg-emerald-500/15 text-emerald-300 border border-emerald-500/30'
                        : h.status === 'detected'
                        ? 'bg-cyan-500/15 text-cyan-300 border border-cyan-500/30'
                        : h.status === 'already_redeemed'
                        ? 'bg-amber-500/15 text-amber-300 border border-amber-500/30'
                        : 'bg-rose-500/15 text-rose-300 border border-rose-500/30'
                    }`}
                  >
                    {h.status}
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
