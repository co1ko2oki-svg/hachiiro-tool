import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Clock,
  Loader2,
  MessageSquare,
  RefreshCw,
  Search,
  Square,
  Trash2,
  User,
} from 'lucide-react';
import { questApi } from '../services/api';
import { AuthUser, DMChannelItem, DeleteJobStatus } from '../types';
import { useToast } from './Toast';
import { EmptyState, PageHeader, ProgressBar, SegmentedControl, StatusBadge } from './ui';

interface DeleterDashboardProps {
  user: AuthUser | null;
  token: string;
}

const DELAY_PRESETS = [
  { id: 'safe', label: 'An toàn (0.5s - 1.2s)', minMs: 500, maxMs: 1200 },
  { id: 'fast', label: 'Nhanh (0.2s - 0.6s)', minMs: 200, maxMs: 600 },
  { id: 'ultra', label: 'Siêu an toàn (1.2s - 2.5s)', minMs: 1200, maxMs: 2500 },
];

export const DeleterDashboard: React.FC<DeleterDashboardProps> = ({ user, token }) => {
  const { toast } = useToast();
  const activeToken = token || user?.tokens?.questToken || '';

  const [mode, setMode] = useState<'user_dm' | 'channel' | 'all_dms'>('user_dm');
  const [targetId, setTargetId] = useState('');
  const [limit, setLimit] = useState<string>('0');
  const [delayPreset, setDelayPreset] = useState<'safe' | 'fast' | 'ultra' | 'custom'>('safe');
  const [minDelayMs, setMinDelayMs] = useState<number>(500);
  const [maxDelayMs, setMaxDelayMs] = useState<number>(1200);

  const [dms, setDms] = useState<DMChannelItem[]>([]);
  const [dmSearch, setDmSearch] = useState('');
  const [dmError, setDmError] = useState<string | null>(null);
  const [loadingDms, setLoadingDms] = useState(false);
  const [job, setJob] = useState<DeleteJobStatus | null>(null);
  const [starting, setStarting] = useState(false);
  const failedTokenRef = useRef<string | null>(null);

  const refreshStatus = useCallback(async () => {
    try {
      const st = await questApi.getDeleterStatus();
      setJob(st);
    } catch {
      // Ignore transient errors
    }
  }, []);

  useEffect(() => {
    refreshStatus();
    const timer = setInterval(refreshStatus, 1000);
    return () => clearInterval(timer);
  }, [refreshStatus]);

  const loadDMs = useCallback(
    async (force = false) => {
      if (!activeToken) return;
      if (!force && failedTokenRef.current === activeToken) return;
      setLoadingDms(true);
      setDmError(null);
      try {
        const res = await questApi.listDMChannels(activeToken);
        failedTokenRef.current = null;
        setDms(res.dms || []);
      } catch (err: any) {
        failedTokenRef.current = activeToken;
        const msg = err?.message || 'Không thể tải danh sách tin nhắn riêng';
        setDmError(msg);
        toast.error(msg);
      } finally {
        setLoadingDms(false);
      }
    },
    [activeToken, toast]
  );

  useEffect(() => {
    if (activeToken) {
      loadDMs(false);
    } else {
      setDms([]);
      setDmError(null);
    }
  }, [activeToken, loadDMs]);

  const filteredDms = useMemo(() => {
    const q = dmSearch.trim().toLowerCase();
    if (!q) return dms;
    return dms.filter(
      (dm) =>
        dm.displayName.toLowerCase().includes(q) ||
        dm.id.includes(q) ||
        (dm.recipientId && dm.recipientId.includes(q))
    );
  }, [dms, dmSearch]);

  const handlePresetChange = (id: 'safe' | 'fast' | 'ultra' | 'custom') => {
    setDelayPreset(id);
    const found = DELAY_PRESETS.find((p) => p.id === id);
    if (found) {
      setMinDelayMs(found.minMs);
      setMaxDelayMs(found.maxMs);
    }
  };

  const handleStart = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeToken) {
      toast.warning('Vui lòng đăng nhập tài khoản trước');
      return;
    }
    if ((mode === 'user_dm' || mode === 'channel') && !targetId.trim()) {
      toast.warning(mode === 'user_dm' ? 'Vui lòng nhập User ID đối phương' : 'Vui lòng nhập Channel ID');
      return;
    }
    setStarting(true);
    try {
      const st = await questApi.startDeleterJob({
        token: activeToken,
        mode,
        targetId: targetId.trim(),
        limit: Math.max(0, parseInt(limit, 10) || 0),
        minDelayMs,
        maxDelayMs,
      });
      setJob(st);
      toast.success('Đã bắt đầu quét & xóa tin nhắn của bạn');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể bắt đầu xóa tin nhắn');
    } finally {
      setStarting(false);
    }
  };

  const handleStop = async () => {
    try {
      const st = await questApi.stopDeleterJob();
      setJob(st);
      toast.info('Đã dừng tiến trình xóa tin nhắn');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể dừng tiến trình');
    }
  };

  const progress =
    job && job.foundCount > 0 ? Math.min(100, (job.deletedCount / job.foundCount) * 100) : 0;

  return (
    <div className="space-y-6">
      <PageHeader
        title="Message Purger"
        description="Quét lịch sử và xóa toàn bộ tin nhắn do chính tài khoản của bạn gửi (có Random Delay né Rate Limit 429)."
        actions={
          <button
            type="button"
            onClick={() => loadDMs(true)}
            disabled={loadingDms || !activeToken}
            className="btn-secondary btn-sm"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loadingDms ? 'animate-spin' : ''}`} />
            <span>Làm mới danh sách DM</span>
          </button>
        }
      />

      <div className="grid grid-cols-1 lg:grid-cols-12 gap-5 items-start">
        {/* Form cấu hình */}
        <form onSubmit={handleStart} className="lg:col-span-7 min-w-0 surface p-5 space-y-4">
          <div className="space-y-2">
            <label className="field-label text-xs">Chế độ xóa</label>
            <SegmentedControl
              ariaLabel="Chế độ xóa tin nhắn"
              value={mode}
              onChange={(v) => setMode(v as 'user_dm' | 'channel' | 'all_dms')}
              options={[
                { value: 'user_dm', label: 'Theo User ID' },
                { value: 'channel', label: 'Theo Channel ID' },
                { value: 'all_dms', label: 'Tất cả DMs' },
              ]}
            />
          </div>

          {mode !== 'all_dms' && (
            <div>
              <label htmlFor="deleter-target" className="field-label text-xs">
                {mode === 'user_dm' ? 'User ID đối phương' : 'Channel ID (DM / Kênh Server)'}
              </label>
              <input
                id="deleter-target"
                type="text"
                value={targetId}
                onChange={(e) => setTargetId(e.target.value)}
                placeholder={
                  mode === 'user_dm'
                    ? 'Nhập User ID hoặc chọn bên danh sách DM...'
                    : 'Nhập Channel ID hoặc chọn bên danh sách DM...'
                }
                className="input font-mono text-xs"
              />
            </div>
          )}

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label htmlFor="deleter-limit" className="field-label text-xs">
                Giới hạn số tin (0 = tất cả)
              </label>
              <input
                id="deleter-limit"
                type="number"
                min={0}
                value={limit}
                onChange={(e) => setLimit(e.target.value)}
                className="input font-mono text-xs"
              />
            </div>

            <div>
              <label htmlFor="deleter-delay" className="field-label text-xs flex items-center gap-1.5">
                <Clock className="w-3.5 h-3.5 text-emerald-400" />
                <span>Random Delay né 429</span>
              </label>
              <select
                id="deleter-delay"
                value={delayPreset}
                onChange={(e) => handlePresetChange(e.target.value as any)}
                className="input text-xs"
              >
                {DELAY_PRESETS.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.label}
                  </option>
                ))}
                <option value="custom">Tùy chỉnh (ms)</option>
              </select>
            </div>
          </div>

          {delayPreset === 'custom' && (
            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="field-label text-xs">Tối thiểu (ms)</label>
                <input
                  type="number"
                  min={0}
                  value={minDelayMs}
                  onChange={(e) => setMinDelayMs(Math.max(0, Number(e.target.value)))}
                  className="input font-mono text-xs"
                />
              </div>
              <div>
                <label className="field-label text-xs">Tối đa (ms)</label>
                <input
                  type="number"
                  min={0}
                  value={maxDelayMs}
                  onChange={(e) => setMaxDelayMs(Math.max(0, Number(e.target.value)))}
                  className="input font-mono text-xs"
                />
              </div>
            </div>
          )}

          {/* Live job progress */}
          {job && job.status !== 'idle' && (
            <div className="p-3.5 rounded-lg bg-canvas border border-line space-y-2">
              <div className="flex items-center justify-between gap-2 text-xs">
                <StatusBadge
                  dot
                  tone={
                    job.running
                      ? 'brand'
                      : job.status === 'completed'
                      ? 'ok'
                      : job.status === 'error'
                      ? 'error'
                      : 'warn'
                  }
                >
                  {job.currentTarget || job.status}
                </StatusBadge>
                <span className="font-mono text-slate-400 tabular-nums">
                  {job.deletedCount}/{job.foundCount}
                  {job.lastDelayMs > 0 ? ` · ${job.lastDelayMs}ms` : ''}
                </span>
              </div>
              <ProgressBar value={progress} tone={job.status === 'completed' ? 'ok' : 'brand'} />
              <p className="text-xs text-slate-400">{job.message}</p>
            </div>
          )}

          <div className="flex items-center gap-2 pt-1">
            {job?.running ? (
              <button
                type="button"
                onClick={handleStop}
                className="btn-danger flex-1 justify-center"
              >
                <Square className="w-3.5 h-3.5 fill-current" />
                <span>Dừng xóa</span>
              </button>
            ) : (
              <button
                type="submit"
                disabled={starting || (mode !== 'all_dms' && !targetId.trim())}
                className="btn-danger flex-1 justify-center"
              >
                {starting ? (
                  <Loader2 className="w-4 h-4 animate-spin" />
                ) : (
                  <Trash2 className="w-4 h-4" />
                )}
                <span>Bắt đầu xóa tin nhắn</span>
              </button>
            )}
          </div>
        </form>

        {/* Danh sách DM chọn nhanh */}
        <div className="lg:col-span-5 min-w-0 surface p-5 space-y-3">
          <div className="flex items-center justify-between gap-2">
            <h2 className="text-sm font-semibold text-white flex items-center gap-2">
              <MessageSquare className="w-4 h-4 text-[#8ea1ff]" />
              <span>Chọn nhanh DM ({dms.length})</span>
            </h2>
            {loadingDms && <Loader2 className="w-4 h-4 animate-spin text-[#8ea1ff]" />}
          </div>

          {dms.length > 0 && (
            <div className="relative">
              <Search className="w-3.5 h-3.5 text-slate-500 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
              <input
                type="text"
                value={dmSearch}
                onChange={(e) => setDmSearch(e.target.value)}
                placeholder="Tìm theo tên hoặc User ID..."
                className="input pl-8 h-8 text-xs"
              />
            </div>
          )}

          {dmError ? (
            <div className="p-4 rounded-lg bg-[#F23F43]/10 border border-[#F23F43]/30 space-y-2.5 text-center">
              <div className="inline-flex items-center gap-1.5 text-xs font-semibold text-[#fda4af]">
                <AlertTriangle className="w-4 h-4 shrink-0" />
                <span>Không thể tải danh sách DM</span>
              </div>
              <p className="text-[11px] text-slate-300 leading-relaxed break-words">{dmError}</p>
              <button
                type="button"
                onClick={() => loadDMs(true)}
                className="btn-secondary btn-sm mx-auto"
              >
                <RefreshCw className="w-3.5 h-3.5" />
                <span>Thử lại</span>
              </button>
            </div>
          ) : filteredDms.length === 0 ? (
            <EmptyState
              icon={<MessageSquare className="w-5 h-5" />}
              title={dmSearch ? 'Không tìm thấy DM phù hợp' : 'Chưa có cuộc trò chuyện DM'}
              description={
                !activeToken
                  ? 'Hãy kết nối User Token Discord để xem danh sách DM.'
                  : dmSearch
                  ? 'Thử từ khóa hoặc User ID khác.'
                  : 'Danh sách tin nhắn riêng hiện đang trống.'
              }
            />
          ) : (
            <div className="space-y-1.5 max-h-[360px] overflow-y-auto pr-1">
              {filteredDms.map((dm) => {
                const selected =
                  targetId === dm.id || (Boolean(dm.recipientId) && targetId === dm.recipientId);
                return (
                  <button
                    key={dm.id}
                    type="button"
                    onClick={() => {
                      if (dm.recipientId && mode === 'user_dm') {
                        setTargetId(dm.recipientId);
                      } else {
                        setMode('channel');
                        setTargetId(dm.id);
                      }
                    }}
                    className={`w-full p-2.5 rounded-lg border flex items-center gap-2.5 text-left transition-colors cursor-pointer ${
                      selected
                        ? 'bg-[#5865F2]/15 border-[#5865F2]/40'
                        : 'bg-canvas hover:bg-raised border-line'
                    }`}
                  >
                    {dm.avatarUrl ? (
                      <img
                        src={dm.avatarUrl}
                        alt={dm.displayName}
                        className="w-8 h-8 rounded-full object-cover shrink-0 border border-line"
                      />
                    ) : (
                      <div className="w-8 h-8 rounded-full bg-[#5865F2]/15 border border-[#5865F2]/30 grid place-items-center shrink-0">
                        <User className="w-4 h-4 text-[#9ba5ff]" />
                      </div>
                    )}
                    <div className="min-w-0 flex-1">
                      <p className="text-xs font-medium text-white truncate">{dm.displayName}</p>
                      <p className="text-[11px] font-mono text-slate-500 truncate">
                        {dm.recipientId ? `User: ${dm.recipientId}` : `Channel: ${dm.id}`}
                      </p>
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
