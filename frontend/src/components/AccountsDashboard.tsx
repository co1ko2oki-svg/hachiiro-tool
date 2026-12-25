import React, { useCallback, useEffect, useState } from 'react';
import {
  CheckCircle2,
  Cpu,
  Loader2,
  Play,
  Plus,
  RefreshCw,
  ShieldCheck,
  Square,
  Trash2,
  Upload,
  UserCheck,
  Users,
  XCircle,
} from 'lucide-react';
import { questApi } from '../services/api';
import { AccountCheckResult, AuthUser, MultiTaskSummary, SavedAccount, UserSubscription } from '../types';
import { useToast } from './Toast';
import { Checkbox, EmptyState, PageHeader, StatusBadge, StatusDot } from './ui';

interface AccountsDashboardProps {
  user: AuthUser | null;
  onSaveAuth: (user: AuthUser | null, sessionToken: string, subscription: UserSubscription | null) => void;
  onRefreshQuests: (silent?: boolean, tokenOverride?: string) => void;
}

export const AccountsDashboard: React.FC<AccountsDashboardProps> = ({
  user,
  onSaveAuth,
  onRefreshQuests,
}) => {
  const { toast } = useToast();
  const [accounts, setAccounts] = useState<SavedAccount[]>([]);
  const [activeId, setActiveId] = useState<string | null>(user?.id || null);
  const [loading, setLoading] = useState(false);
  const [checking, setChecking] = useState(false);
  const [checkMap, setCheckMap] = useState<Record<string, AccountCheckResult>>({});

  // Import panel
  const [showImport, setShowImport] = useState(false);
  const [importText, setImportText] = useState('');
  const [importing, setImporting] = useState(false);

  // Multi-Task Concurrent Hub
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [runQuests, setRunQuests] = useState(true);
  const [runPlaytime, setRunPlaytime] = useState(true);
  const [playtimeHours, setPlaytimeHours] = useState(100);
  const [runSniper, setRunSniper] = useState(false);
  const [runLyric, setRunLyric] = useState(false);
  const [multiWebhook, setMultiWebhook] = useState(
    () => localStorage.getItem('hachiiro_sniper_webhook') || ''
  );
  const [multiSummary, setMultiSummary] = useState<MultiTaskSummary | null>(null);
  const [multiLoading, setMultiLoading] = useState(false);

  const loadAccounts = useCallback(async () => {
    setLoading(true);
    try {
      const [res, mSum] = await Promise.all([
        questApi.listSavedAccounts(),
        questApi.getMultiStatus().catch(() => null),
      ]);
      const list = res.users || [];
      setAccounts(list);
      setActiveId(res.activeUserId || user?.id || null);
      if (mSum) setMultiSummary(mSum);
      setSelectedIds((prev) => (prev.length === 0 ? list.map((a) => a.id) : prev));
    } catch (err: any) {
      toast.error(err?.message || 'Không thể tải danh sách tài khoản');
    } finally {
      setLoading(false);
    }
  }, [toast, user?.id]);

  useEffect(() => {
    loadAccounts();
    const timer = setInterval(() => {
      questApi.getMultiStatus().then(setMultiSummary).catch(() => {});
    }, 2000);
    return () => clearInterval(timer);
  }, [loadAccounts]);

  const toggleAccountSelect = (id: string) => {
    setSelectedIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const handleStartMulti = async () => {
    if (selectedIds.length === 0) {
      toast.warning('Chọn ít nhất 1 tài khoản để chạy Multi');
      return;
    }
    if (!runQuests && !runPlaytime && !runSniper && !runLyric) {
      toast.warning('Chọn ít nhất 1 tác vụ để chạy đồng thời');
      return;
    }
    setMultiLoading(true);
    try {
      localStorage.setItem('hachiiro_sniper_webhook', multiWebhook.trim());
      const res = await questApi.startMultiTasks({
        accountIds: selectedIds,
        runQuests,
        runPlaytime,
        playtimeMode: 'playtime',
        playtimeHours,
        runSniper,
        webhookUrl: multiWebhook.trim(),
        runLyric,
        lyricLines: ['Hachiiro Multi-Ops Active', 'Discord Automation Suite'],
        lyricEmoji: '⚡',
      });
      setMultiSummary(res.summary);
      toast.success(`Đã bật đồng thời: ${res.started.join(' + ')}`);
    } catch (err: any) {
      toast.error(err?.message || 'Không thể chạy Cày Multi');
    } finally {
      setMultiLoading(false);
    }
  };

  const handleStopMulti = async () => {
    setMultiLoading(true);
    try {
      const res = await questApi.stopMultiTasks();
      setMultiSummary(res.summary);
      toast.info('Đã dừng toàn bộ tác vụ Cày Multi');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể dừng');
    } finally {
      setMultiLoading(false);
    }
  };

  const handleCheckAll = async (targetId?: string) => {
    setChecking(true);
    try {
      const res = await questApi.checkSavedAccounts(targetId);
      const next: Record<string, AccountCheckResult> = { ...checkMap };
      let liveCount = 0;
      let deadCount = 0;
      for (const r of res.results || []) {
        next[r.id] = r;
        if (r.live) liveCount++;
        else deadCount++;
      }
      setCheckMap(next);
      toast.info(`Kiểm tra xong: ${liveCount} Live, ${deadCount} Die`);
      loadAccounts();
    } catch (err: any) {
      toast.error(err?.message || 'Kiểm tra tài khoản thất bại');
    } finally {
      setChecking(false);
    }
  };

  const handleSwitch = async (id: string) => {
    try {
      const res = await questApi.switchSavedAccount(id);
      onSaveAuth(res.account, res.sessionToken, res.subscription);
      setActiveId(id);
      if (res.account?.tokens?.questToken) {
        onRefreshQuests(false, res.account.tokens.questToken);
      }
      toast.success(`Đã chuyển sang tài khoản @${res.account.username}`);
    } catch (err: any) {
      toast.error(err?.message || 'Không thể chuyển tài khoản');
    }
  };

  const handleDelete = async (id: string, username: string) => {
    try {
      await questApi.deleteSavedAccount(id);
      setAccounts((prev) => prev.filter((a) => a.id !== id));
      toast.info(`Đã xóa tài khoản @${username} khỏi danh sách`);
    } catch (err: any) {
      toast.error(err?.message || 'Không thể xóa tài khoản');
    }
  };

  const handleBulkImport = async (e: React.FormEvent) => {
    e.preventDefault();
    const lines = importText
      .split(/\r?\n/)
      .map((l) => l.trim())
      .filter((l) => l && !l.startsWith('#'));
    if (lines.length === 0) {
      toast.warning('Vui lòng dán ít nhất 1 Discord Token');
      return;
    }
    setImporting(true);
    try {
      const res = await questApi.importAccountTokens(lines);
      toast.success(
        `Đã thêm ${res.imported} tài khoản${res.failed.length > 0 ? ` (${res.failed.length} token lỗi)` : ''}`
      );
      setImportText('');
      setShowImport(false);
      loadAccounts();
    } catch (err: any) {
      toast.error(err?.message || 'Import token thất bại');
    } finally {
      setImporting(false);
    }
  };

  return (
    <div className="space-y-6">
      <PageHeader
        title="Quản lý nhiều tài khoản"
        description="Lưu nhiều tài khoản Discord, kiểm tra Live/Die và chuyển đổi nhanh giữa các tài khoản."
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => handleCheckAll()}
              disabled={checking || accounts.length === 0}
              className="btn-secondary btn-sm"
            >
              {checking ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <ShieldCheck className="w-3.5 h-3.5 text-emerald-400" />
              )}
              <span>Check Live/Die</span>
            </button>
            <button
              type="button"
              onClick={() => setShowImport((v) => !v)}
              className="btn-primary btn-sm"
            >
              <Plus className="w-3.5 h-3.5" />
              <span>Thêm nhiều Token</span>
            </button>
            <button
              type="button"
              onClick={loadAccounts}
              disabled={loading}
              className="btn-secondary btn-sm"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
              <span>Làm mới</span>
            </button>
          </div>
        }
      />

      {accounts.length > 0 && (
        <div className="surface p-5 space-y-4">
          <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
            <div>
              <h2 className="text-sm font-semibold text-white flex items-center gap-2">
                <Cpu className="w-4 h-4 text-emerald-400" />
                <span>Cày Multi · Chạy đồng thời nhiều tác vụ &amp; nhiều tài khoản</span>
              </h2>
              <p className="text-xs text-slate-400 mt-0.5">
                Chọn danh sách tài khoản bên dưới rồi bật đồng thời Quest, Cày Giờ Chơi, Nitro/Decor Sniper và Status Lyric cùng lúc.
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-2 font-mono text-[11px]">
              <StatusBadge tone={(multiSummary?.questsRunning || 0) > 0 ? 'ok' : 'idle'}>
                Quest: {multiSummary?.questsRunning || 0}
              </StatusBadge>
              <StatusBadge tone={(multiSummary?.playtimeActive || 0) > 0 ? 'ok' : 'idle'}>
                Giờ chơi: {multiSummary?.playtimeActive || 0}
              </StatusBadge>
              <StatusBadge tone={multiSummary?.nitroSniper?.running ? 'brand' : 'idle'}>
                Sniper: {multiSummary?.nitroSniper?.running ? 'ON' : 'OFF'}
              </StatusBadge>
            </div>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-3 pt-1">
            <div className="p-3 rounded-lg bg-canvas border border-line flex items-center justify-between">
              <Checkbox checked={runQuests} onChange={setRunQuests} label="Auto Quest" />
            </div>
            <div className="p-3 rounded-lg bg-canvas border border-line flex items-center justify-between gap-2">
              <Checkbox checked={runPlaytime} onChange={setRunPlaytime} label="Cày Giờ Chơi" />
              <input
                type="number"
                min={1}
                max={5000}
                value={playtimeHours}
                onChange={(e) => setPlaytimeHours(Math.max(1, Number(e.target.value) || 100))}
                className="input h-7 w-16 text-center font-mono text-xs px-1"
                title="Số giờ mục tiêu"
              />
            </div>
            <div className="p-3 rounded-lg bg-canvas border border-line flex items-center justify-between">
              <Checkbox checked={runSniper} onChange={setRunSniper} label="Nitro & Decor Sniper" />
            </div>
            <div className="p-3 rounded-lg bg-canvas border border-line flex items-center justify-between">
              <Checkbox checked={runLyric} onChange={setRunLyric} label="Status Lyric" />
            </div>
          </div>

          <div className="flex flex-col sm:flex-row gap-2">
            <input
              type="url"
              value={multiWebhook}
              onChange={(e) => setMultiWebhook(e.target.value)}
              placeholder="Webhook URL (tuỳ chọn cho Sniper khi chạy Multi)..."
              className="input font-mono text-xs flex-1"
            />
            <button
              type="button"
              onClick={() =>
                setSelectedIds(selectedIds.length === accounts.length ? [] : accounts.map((a) => a.id))
              }
              className="btn-secondary btn-sm shrink-0"
            >
              {selectedIds.length === accounts.length ? 'Bỏ chọn tất cả' : `Chọn tất cả (${accounts.length})`}
            </button>
            <button
              type="button"
              onClick={handleStartMulti}
              disabled={multiLoading || selectedIds.length === 0}
              className="btn-primary btn-sm shrink-0"
            >
              {multiLoading ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Play className="w-3.5 h-3.5 fill-current" />}
              <span>Chạy Multi ({selectedIds.length} acc)</span>
            </button>
            <button
              type="button"
              onClick={handleStopMulti}
              disabled={multiLoading}
              className="btn-danger btn-sm shrink-0"
            >
              <Square className="w-3.5 h-3.5 fill-current" />
              <span>Dừng Multi</span>
            </button>
          </div>
        </div>
      )}

      {showImport && (
        <form onSubmit={handleBulkImport} className="surface p-5 space-y-3">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold text-white flex items-center gap-2">
              <Upload className="w-4 h-4 text-indigo-400" />
              <span>Import hàng loạt Token Discord</span>
            </h2>
            <span className="text-xs text-slate-400">Mỗi dòng 1 Token</span>
          </div>
          <textarea
            rows={4}
            value={importText}
            onChange={(e) => setImportText(e.target.value)}
            placeholder="Dán danh sách Discord Token (mỗi dòng 1 token)..."
            className="input h-auto py-2.5 font-mono text-xs resize-y"
          />
          <div className="flex items-center justify-end gap-2">
            <button
              type="button"
              onClick={() => setShowImport(false)}
              className="btn-ghost btn-sm"
            >
              Đóng
            </button>
            <button
              type="submit"
              disabled={importing || !importText.trim()}
              className="btn-primary btn-sm"
            >
              {importing ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <CheckCircle2 className="w-3.5 h-3.5" />}
              <span>Xác thực &amp; Lưu</span>
            </button>
          </div>
        </form>
      )}

      {accounts.length === 0 ? (
        <div className="surface">
          <EmptyState
            icon={<Users className="w-8 h-8" />}
            title="Chưa có tài khoản nào được lưu"
            description="Đăng nhập hoặc bấm 'Thêm nhiều Token' để quản lý và chuyển nhanh giữa nhiều tài khoản."
          />
        </div>
      ) : (
        <div className="surface overflow-hidden divide-y divide-line">
          {accounts.map((acc) => {
            const isCurrent = acc.id === activeId || acc.id === user?.id;
            const check = checkMap[acc.id];
            const maskedTok =
              acc.token && acc.token.length > 16
                ? `${acc.token.slice(0, 8)}...${acc.token.slice(-6)}`
                : acc.token || 'Chưa có token';

            return (
              <div
                key={acc.id}
                className="p-4 flex flex-col sm:flex-row sm:items-center justify-between gap-4 hover:bg-raised/60 transition-colors"
              >
                <div className="flex items-center gap-3 min-w-0">
                  <input
                    type="checkbox"
                    checked={selectedIds.includes(acc.id)}
                    onChange={() => toggleAccountSelect(acc.id)}
                    aria-label={`Chọn @${acc.username} để chạy Multi`}
                    className="w-4 h-4 accent-emerald-500 rounded cursor-pointer shrink-0"
                  />
                  {acc.avatarUrl ? (
                    <img
                      src={acc.avatarUrl}
                      alt={acc.username}
                      className="w-10 h-10 rounded-full object-cover border border-line shrink-0"
                    />
                  ) : (
                    <div className="w-10 h-10 rounded-full bg-indigo-500/20 border border-indigo-500/30 grid place-items-center text-sm font-bold text-indigo-300 shrink-0">
                      {(acc.username?.[0] || 'U').toUpperCase()}
                    </div>
                  )}

                  <div className="min-w-0 space-y-0.5">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-semibold text-white truncate">
                        @{acc.username}
                      </span>
                      {isCurrent && (
                        <span className="px-2 py-0.5 rounded bg-indigo-500/15 border border-indigo-500/30 text-indigo-300 text-[11px] font-medium">
                          Đang dùng
                        </span>
                      )}
                      {check && (
                        <span
                          className={`inline-flex items-center gap-1 px-2 py-0.5 rounded text-[11px] font-mono ${
                            check.live
                              ? 'bg-emerald-500/15 text-emerald-300 border border-emerald-500/30'
                              : 'bg-rose-500/15 text-rose-300 border border-rose-500/30'
                          }`}
                        >
                          {check.live ? (
                            <>
                              <StatusDot tone="ok" />
                              LIVE
                            </>
                          ) : (
                            <>
                              <XCircle className="w-3 h-3" />
                              DIE
                            </>
                          )}
                        </span>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-slate-400 font-mono">
                      <span>ID: {acc.id}</span>
                      <span>Token: {maskedTok}</span>
                    </div>
                  </div>
                </div>

                <div className="flex items-center gap-2 shrink-0">
                  {!isCurrent && (
                    <button
                      type="button"
                      onClick={() => handleSwitch(acc.id)}
                      className="btn-primary btn-sm"
                    >
                      <UserCheck className="w-3.5 h-3.5" />
                      <span>Chuyển sang acc này</span>
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => handleCheckAll(acc.id)}
                    disabled={checking}
                    className="btn-secondary btn-sm"
                  >
                    Kiểm tra
                  </button>
                  <button
                    type="button"
                    onClick={() => handleDelete(acc.id, acc.username)}
                    className="btn-danger btn-sm px-2.5"
                    title="Xóa khỏi danh sách"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
};
