import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Loader2,
  LogOut,
  Music,
  Play,
  RefreshCw,
  RotateCcw,
  Search,
  Server,
  ShieldOff,
  Square,
  User,
  UserMinus,
} from 'lucide-react';
import { questApi } from '../services/api';
import {
  AccountGuildItem,
  AccountRelationshipItem,
  AuthUser,
  CleanupJobStatus,
  LyricStatusState,
} from '../types';
import { useToast } from './Toast';
import { EmptyState, PageHeader, ProgressBar, StatusDot, Switch } from './ui';

interface ModuleProps {
  user: AuthUser | null;
  token: string;
}

type CleanupViewMode = 'leave_servers' | 'remove_friends' | 'unblock_users';

const CLEANUP_META: Record<
  CleanupViewMode,
  {
    title: string;
    description: string;
    action: 'leave_guilds' | 'remove_friends' | 'unblock_users';
    buttonLabel: string;
    icon: React.ComponentType<{ className?: string }>;
  }
> = {
  leave_servers: {
    title: 'Server đang tham gia & Reset',
    description: 'Xem toàn bộ server hiện tại, rời từng server hoặc rời tất cả / Reset toàn bộ tài khoản.',
    action: 'leave_guilds',
    buttonLabel: 'Rời tất cả Server',
    icon: LogOut,
  },
  remove_friends: {
    title: 'Danh sách Bạn bè',
    description: 'Xem toàn bộ bạn bè và lời mời kết bạn, xóa từng người hoặc xóa tất cả.',
    action: 'remove_friends',
    buttonLabel: 'Xóa tất cả Bạn bè',
    icon: UserMinus,
  },
  unblock_users: {
    title: 'Danh sách User đang Block',
    description: 'Xem toàn bộ người dùng đang bị chặn và gỡ block từng người một hoặc gỡ tất cả.',
    action: 'unblock_users',
    buttonLabel: 'Bỏ Block tất cả',
    icon: ShieldOff,
  },
};

export const CleanupModuleDashboard: React.FC<ModuleProps & { mode: CleanupViewMode }> = ({
  user,
  token,
  mode,
}) => {
  const { toast } = useToast();
  const activeToken = token || user?.tokens?.questToken || '';
  const meta = CLEANUP_META[mode];
  const Icon = meta.icon;

  const [job, setJob] = useState<CleanupJobStatus | null>(null);
  const [deleteOwned, setDeleteOwned] = useState(false);
  const [starting, setStarting] = useState(false);

  const [guilds, setGuilds] = useState<AccountGuildItem[]>([]);
  const [relations, setRelations] = useState<AccountRelationshipItem[]>([]);
  const [loadingList, setLoadingList] = useState(false);
  const [listError, setListError] = useState<string | null>(null);
  const [itemBusy, setItemBusy] = useState<Record<string, boolean>>({});
  const [search, setSearch] = useState('');

  const failedKeyRef = useRef<string | null>(null);

  const loadItems = useCallback(
    async (force = false) => {
      if (!activeToken) return;
      const key = `${activeToken}:${mode}`;
      if (!force && failedKeyRef.current === key) return;
      setLoadingList(true);
      setListError(null);
      try {
        if (mode === 'leave_servers') {
          const res = await questApi.listAccountGuilds(activeToken);
          failedKeyRef.current = null;
          setGuilds(res.guilds || []);
        } else {
          const res = await questApi.listAccountRelationships(
            activeToken,
            mode === 'unblock_users' ? 'blocked' : 'friends'
          );
          failedKeyRef.current = null;
          setRelations(res.items || []);
        }
      } catch (err: any) {
        failedKeyRef.current = key;
        const msg = err?.message || 'Không thể tải danh sách từ Discord';
        setListError(msg);
        toast.error(msg);
      } finally {
        setLoadingList(false);
      }
    },
    [activeToken, mode, toast]
  );

  const pollStatus = useCallback(async () => {
    try {
      const st = await questApi.getCleanupStatus();
      setJob(st);
    } catch {
      // Ignore transient errors
    }
  }, []);

  useEffect(() => {
    loadItems();
  }, [loadItems]);

  useEffect(() => {
    pollStatus();
    const timer = setInterval(pollStatus, 1200);
    return () => clearInterval(timer);
  }, [pollStatus]);

  const runBulkAction = async (
    action: 'leave_guilds' | 'remove_friends' | 'unblock_users' | 'reset_account',
    label: string
  ) => {
    if (!activeToken) {
      toast.warning('Vui lòng đăng nhập tài khoản trước');
      return;
    }
    setStarting(true);
    try {
      const st = await questApi.startCleanupJob({
        token: activeToken,
        action,
        deleteOwned,
      });
      setJob(st);
      toast.success(`Đã bắt đầu: ${label}`);
    } catch (err: any) {
      toast.error(err?.message || 'Không thể bắt đầu tác vụ');
    } finally {
      setStarting(false);
    }
  };

  const handleStop = async () => {
    try {
      const st = await questApi.stopCleanupJob();
      setJob(st);
      toast.info('Đã dừng tác vụ');
      loadItems();
    } catch (err: any) {
      toast.error(err?.message || 'Không thể dừng tác vụ');
    }
  };

  const handleLeaveOneGuild = async (g: AccountGuildItem) => {
    if (!activeToken) return;
    setItemBusy((prev) => ({ ...prev, [g.id]: true }));
    try {
      await questApi.leaveSingleGuild({
        token: activeToken,
        guildId: g.id,
        deleteOwned,
        isOwner: g.owner,
      });
      setGuilds((prev) => prev.filter((x) => x.id !== g.id));
      toast.success(g.owner && deleteOwned ? `Đã xóa server: ${g.name}` : `Đã rời server: ${g.name}`);
    } catch (err: any) {
      toast.error(err?.message || 'Không thể rời server');
    } finally {
      setItemBusy((prev) => ({ ...prev, [g.id]: false }));
    }
  };

  const handleDeleteOneRelation = async (r: AccountRelationshipItem) => {
    if (!activeToken) return;
    setItemBusy((prev) => ({ ...prev, [r.id]: true }));
    try {
      await questApi.deleteSingleRelationship(activeToken, r.id);
      setRelations((prev) => prev.filter((x) => x.id !== r.id));
      toast.success(
        mode === 'unblock_users' ? `Đã bỏ block ${r.displayName}` : `Đã xóa bạn ${r.displayName}`
      );
    } catch (err: any) {
      toast.error(err?.message || 'Không thể thực hiện');
    } finally {
      setItemBusy((prev) => ({ ...prev, [r.id]: false }));
    }
  };

  const filteredGuilds = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return guilds;
    return guilds.filter((g) => g.name.toLowerCase().includes(q) || g.id.includes(q));
  }, [guilds, search]);

  const filteredRelations = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return relations;
    return relations.filter(
      (r) =>
        r.displayName.toLowerCase().includes(q) ||
        r.username.toLowerCase().includes(q) ||
        r.id.includes(q)
    );
  }, [relations, search]);

  const pct = job && job.total > 0 ? Math.min(100, (job.done / job.total) * 100) : 0;

  return (
    <div className="space-y-5 max-w-5xl mx-auto">
      <PageHeader
        title={meta.title}
        description={meta.description}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => loadItems(true)}
              disabled={loadingList}
              className="btn-secondary btn-sm"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loadingList ? 'animate-spin' : ''}`} />
              <span>Tải lại danh sách</span>
            </button>
            <button
              type="button"
              disabled={job?.running || starting}
              onClick={() => runBulkAction(meta.action, meta.buttonLabel)}
              className="btn-primary btn-sm"
            >
              {starting ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Icon className="w-3.5 h-3.5" />}
              <span>{meta.buttonLabel}</span>
            </button>
            {mode === 'leave_servers' && (
              <button
                type="button"
                disabled={job?.running || starting}
                onClick={() => runBulkAction('reset_account', 'Reset toàn bộ Account')}
                className="btn-danger btn-sm"
              >
                <RotateCcw className="w-3.5 h-3.5" />
                <span>Reset Account</span>
              </button>
            )}
          </div>
        }
      />

      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div className="relative w-full sm:w-72">
          <Search className="w-3.5 h-3.5 text-slate-400 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
          <input
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Tìm theo tên hoặc ID..."
            className="input pl-8 text-xs"
          />
        </div>

        {mode === 'leave_servers' && (
          <div className="flex items-center gap-2.5 text-xs text-slate-300">
            <Switch
              checked={deleteOwned}
              onChange={() => setDeleteOwned((v) => !v)}
              label="Xóa cả Server làm chủ"
            />
            <span>Xóa luôn Server tự tạo</span>
          </div>
        )}
      </div>

      {job && job.status !== 'idle' && (
        <div className="surface p-4 space-y-2">
          <div className="flex items-center justify-between text-xs">
            <span className="inline-flex items-center gap-1.5 font-medium text-white">
              <StatusDot
                tone={
                  job.running ? 'brand' : job.status === 'completed' ? 'ok' : 'warn'
                }
              />
              {job.message || job.action}
            </span>
            <span className="font-mono text-slate-400">
              {job.done}/{job.total} (OK: {job.success})
            </span>
          </div>
          <ProgressBar value={pct} tone={job.status === 'completed' ? 'ok' : 'brand'} />
          {job.running && (
            <div className="flex justify-end">
              <button type="button" onClick={handleStop} className="btn-danger btn-sm">
                <Square className="w-3 h-3 fill-current" />
                <span>Dừng lại</span>
              </button>
            </div>
          )}
        </div>
      )}

      {/* Live List */}
      <div className="surface overflow-hidden">
        {loadingList ? (
          <div className="py-16 flex flex-col items-center gap-2.5 text-xs text-slate-400">
            <Loader2 className="w-5 h-5 animate-spin text-white" />
            <span>Đang tải dữ liệu từ Discord...</span>
          </div>
        ) : listError ? (
          <div className="p-8 flex flex-col items-center text-center gap-3">
            <AlertTriangle className="w-6 h-6 text-[#F23F43]" />
            <div className="space-y-1 max-w-md">
              <p className="text-sm font-semibold text-white">Không thể tải dữ liệu từ Discord</p>
              <p className="text-xs text-slate-400 break-words">{listError}</p>
            </div>
            <button type="button" onClick={() => loadItems(true)} className="btn-secondary btn-sm">
              <RefreshCw className="w-3.5 h-3.5" />
              <span>Thử lại</span>
            </button>
          </div>
        ) : mode === 'leave_servers' ? (
          filteredGuilds.length === 0 ? (
            <EmptyState
              icon={<Server className="w-7 h-7" />}
              title="Không có server nào"
              description="Tài khoản chưa tham gia server nào hoặc không khớp bộ lọc."
            />
          ) : (
            <div className="divide-y divide-line">
              {filteredGuilds.map((g) => (
                <div
                  key={g.id}
                  className="p-3.5 flex items-center justify-between gap-3 hover:bg-overlay/50 transition-colors"
                >
                  <div className="flex items-center gap-3 min-w-0">
                    {g.icon ? (
                      <img
                        src={g.icon}
                        alt={g.name}
                        className="w-9 h-9 rounded-lg object-cover border border-line shrink-0"
                      />
                    ) : (
                      <div className="w-9 h-9 rounded-lg bg-canvas border border-line grid place-items-center text-xs font-bold text-slate-300 shrink-0">
                        {(g.name[0] || 'S').toUpperCase()}
                      </div>
                    )}
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <p className="text-xs font-semibold text-white truncate">{g.name}</p>
                        {g.owner && (
                          <span className="px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/30 text-amber-300 text-[10px] font-mono">
                            OWNER
                          </span>
                        )}
                      </div>
                      <p className="text-[11px] font-mono text-slate-500">ID: {g.id}</p>
                    </div>
                  </div>

                  <button
                    type="button"
                    disabled={itemBusy[g.id] || (g.owner && !deleteOwned)}
                    onClick={() => handleLeaveOneGuild(g)}
                    className="btn-danger btn-sm shrink-0"
                    title={g.owner && !deleteOwned ? 'Bật "Xóa luôn Server tự tạo" để xóa server bạn sở hữu' : undefined}
                  >
                    {itemBusy[g.id] ? (
                      <Loader2 className="w-3.5 h-3.5 animate-spin" />
                    ) : (
                      <LogOut className="w-3.5 h-3.5" />
                    )}
                    <span>{g.owner ? (deleteOwned ? 'Xóa Server' : 'Chủ sở hữu') : 'Rời Server'}</span>
                  </button>
                </div>
              ))}
            </div>
          )
        ) : filteredRelations.length === 0 ? (
          <EmptyState
            icon={<User className="w-7 h-7" />}
            title={mode === 'unblock_users' ? 'Không có user nào bị chặn' : 'Danh sách bạn bè trống'}
          />
        ) : (
          <div className="divide-y divide-line">
            {filteredRelations.map((r) => (
              <div
                key={r.id}
                className="p-3.5 flex items-center justify-between gap-3 hover:bg-overlay/50 transition-colors"
              >
                <div className="flex items-center gap-3 min-w-0">
                  {r.avatarUrl ? (
                    <img
                      src={r.avatarUrl}
                      alt={r.username}
                      className="w-9 h-9 rounded-full object-cover border border-line shrink-0"
                    />
                  ) : (
                    <div className="w-9 h-9 rounded-full bg-canvas border border-line grid place-items-center text-xs font-bold text-slate-300 shrink-0">
                      {(r.username[0] || 'U').toUpperCase()}
                    </div>
                  )}
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <p className="text-xs font-semibold text-white truncate">{r.displayName}</p>
                      {r.type === 3 && (
                        <span className="px-1.5 py-0.5 rounded bg-white/10 text-[10px] font-mono text-slate-300">
                          Lời mời đến
                        </span>
                      )}
                      {r.type === 4 && (
                        <span className="px-1.5 py-0.5 rounded bg-white/10 text-[10px] font-mono text-slate-300">
                          Đã gửi lời mời
                        </span>
                      )}
                    </div>
                    <p className="text-[11px] font-mono text-slate-500">ID: {r.id}</p>
                  </div>
                </div>

                <button
                  type="button"
                  disabled={itemBusy[r.id]}
                  onClick={() => handleDeleteOneRelation(r)}
                  className={mode === 'unblock_users' ? 'btn-secondary btn-sm shrink-0' : 'btn-danger btn-sm shrink-0'}
                >
                  {itemBusy[r.id] ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : mode === 'unblock_users' ? (
                    <ShieldOff className="w-3.5 h-3.5" />
                  ) : (
                    <UserMinus className="w-3.5 h-3.5" />
                  )}
                  <span>{mode === 'unblock_users' ? 'Bỏ Block' : 'Xóa bạn'}</span>
                </button>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
};

const SAMPLE_LYRICS = `Em ơi đừng khóc bóng tối trước mắt sẽ bắt em đi
Em ơi đừng lo em ơi đừng cho tương lai vụt tắt
Sâu trong màu mắt có chút tiếc nuối phút cuối chỉ vì
Em đâu hề sai em đâu thể mãi để trái tim đau`;

export const LyricStatusDashboard: React.FC<ModuleProps> = ({ user, token }) => {
  const { toast } = useToast();
  const activeToken = token || user?.tokens?.questToken || '';

  const [lyricText, setLyricText] = useState(SAMPLE_LYRICS);
  const [lyricEmoji, setLyricEmoji] = useState('🎵');
  const [presence, setPresence] = useState<'online' | 'idle' | 'dnd' | 'invisible'>('online');
  const [intervalSec, setIntervalSec] = useState(5);
  const [lyricState, setLyricState] = useState<LyricStatusState | null>(null);
  const [lyricLoading, setLyricLoading] = useState(false);

  const pollStatus = useCallback(async () => {
    try {
      const l = await questApi.getLyricStatus();
      setLyricState(l);
    } catch {
      // Ignore transient errors
    }
  }, []);

  useEffect(() => {
    pollStatus();
    const timer = setInterval(pollStatus, 1500);
    return () => clearInterval(timer);
  }, [pollStatus]);

  const handleStartLyric = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeToken) {
      toast.warning('Vui lòng đăng nhập tài khoản trước');
      return;
    }
    const lines = lyricText
      .split(/\r?\n/)
      .map((l) => l.trim())
      .filter(Boolean);
    if (lines.length === 0) {
      toast.warning('Vui lòng nhập ít nhất 1 dòng lyric');
      return;
    }
    setLyricLoading(true);
    try {
      const st = await questApi.startLyricStatus({
        token: activeToken,
        lines,
        emoji: lyricEmoji.trim(),
        presence,
        intervalSec: Math.max(3, intervalSec),
      });
      setLyricState(st);
      toast.success(`Đã bật chạy Status theo ${lines.length} câu lyric`);
    } catch (err: any) {
      toast.error(err?.message || 'Không thể bật Status Lyric');
    } finally {
      setLyricLoading(false);
    }
  };

  const handleStopLyric = async () => {
    setLyricLoading(true);
    try {
      const st = await questApi.stopLyricStatus(activeToken);
      setLyricState(st);
      toast.info('Đã dừng chạy & xóa Status Lyric khỏi tài khoản');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể dừng Status Lyric');
    } finally {
      setLyricLoading(false);
    }
  };

  return (
    <div className="space-y-6 max-w-3xl mx-auto">
      <PageHeader
        title="Custom Status theo Lyric bài hát"
        description="Tự động xoay vòng từng câu lyric bài hát lên dòng trạng thái (Custom Status) trên Discord."
        meta={
          lyricState?.running ? (
            <span className="inline-flex items-center gap-1.5 text-xs font-mono text-emerald-400">
              <StatusDot tone="ok" />
              Đang chạy ({lyricState.currentIndex + 1}/{lyricState.totalLines})
            </span>
          ) : undefined
        }
      />

      <form onSubmit={handleStartLyric} className="surface p-5 space-y-4">
        <div>
          <label htmlFor="lyric-lines" className="field-label text-xs flex items-center gap-1.5">
            <Music className="w-3.5 h-3.5 text-emerald-400" />
            <span>Danh sách câu Lyric (mỗi dòng 1 câu)</span>
          </label>
          <textarea
            id="lyric-lines"
            rows={6}
            value={lyricText}
            onChange={(e) => setLyricText(e.target.value)}
            placeholder="Dán lời bài hát vào đây..."
            className="input h-auto py-2.5 text-xs resize-y"
          />
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <div>
            <label htmlFor="lyric-emoji" className="field-label text-xs">
              Emoji kèm theo
            </label>
            <input
              id="lyric-emoji"
              type="text"
              value={lyricEmoji}
              onChange={(e) => setLyricEmoji(e.target.value)}
              placeholder="🎵"
              className="input text-xs"
            />
          </div>

          <div>
            <label htmlFor="lyric-presence" className="field-label text-xs">
              Trạng thái
            </label>
            <select
              id="lyric-presence"
              value={presence}
              onChange={(e) => setPresence(e.target.value as any)}
              className="input text-xs"
            >
              <option value="online">Online</option>
              <option value="idle">Idle (Chờ)</option>
              <option value="dnd">DND (Bận)</option>
              <option value="invisible">Invisible</option>
            </select>
          </div>

          <div>
            <label htmlFor="lyric-interval" className="field-label text-xs">
              Đổi mỗi (giây, ≥ 3s)
            </label>
            <input
              id="lyric-interval"
              type="number"
              min={3}
              max={120}
              value={intervalSec}
              onChange={(e) => setIntervalSec(Math.max(3, Number(e.target.value) || 5))}
              className="input font-mono text-xs"
            />
          </div>
        </div>

        {lyricState?.running && (
          <div className="p-3 rounded-lg bg-canvas border border-line text-xs flex items-center justify-between gap-2">
            <span className="text-slate-300 truncate">
              Đang hiện: <strong className="text-emerald-300">{lyricState.emoji} {lyricState.currentLine}</strong>
            </span>
            {lyricState.lastError && (
              <span className="text-rose-300 font-mono truncate max-w-[260px]" title={lyricState.lastError}>
                {lyricState.lastError}
              </span>
            )}
          </div>
        )}

        <div className="flex items-center gap-2">
          {lyricState?.running ? (
            <button
              type="button"
              onClick={handleStopLyric}
              disabled={lyricLoading}
              className="btn-danger flex-1 justify-center"
            >
              <Square className="w-3.5 h-3.5 fill-current" />
              <span>Dừng chạy Lyric</span>
            </button>
          ) : (
            <button
              type="submit"
              disabled={lyricLoading || !lyricText.trim()}
              className="btn-primary flex-1 justify-center"
            >
              {lyricLoading ? (
                <Loader2 className="w-4 h-4 animate-spin" />
              ) : (
                <Play className="w-3.5 h-3.5 fill-current" />
              )}
              <span>Bắt đầu chạy Status Lyric</span>
            </button>
          )}
        </div>
      </form>
    </div>
  );
};
