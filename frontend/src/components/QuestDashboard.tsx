import React, { useMemo, useState } from 'react';
import {
  Check,
  Clock,
  Gamepad2,
  Gift,
  LayoutGrid,
  List,
  Loader2,
  Play,
  RefreshCw,
  Search,
  Square,
  Video,
} from 'lucide-react';
import { AuthUser, QuestDTO, QuestJob } from '../types';
import { questApi } from '../services/api';
import { useToast } from './Toast';
import { EmptyState, PageHeader, ProgressBar, SegmentedControl, StatusDot } from './ui';
import { QuestBanner, QuestThumbnail } from './QuestThumbnail';

interface QuestDashboardProps {
  user?: AuthUser | null;
  token?: string;
  quests: QuestDTO[];
  jobs: Map<string, QuestJob>;
  loading: boolean;
  onRefresh: (silent?: boolean, tokenOverride?: string) => void;
}

type QuestFilter = 'available' | 'running' | 'video' | 'game' | 'completed' | 'all';
type ViewMode = 'cards' | 'table';

const isJobActive = (job?: QuestJob) =>
  job?.status === 'running' || job?.status === 'enrolling' || job?.status === 'idle';

const formatShortDate = (dateStr?: string) => {
  if (!dateStr) return null;
  const d = new Date(dateStr);
  if (isNaN(d.getTime())) return null;
  const expired = d.getTime() <= Date.now();
  const dd = String(d.getDate()).padStart(2, '0');
  const mm = String(d.getMonth() + 1).padStart(2, '0');
  return {
    label: expired ? 'Đã hết hạn' : `Hết hạn ${dd}/${mm}`,
    isExpired: expired,
  };
};

export const QuestDashboard: React.FC<QuestDashboardProps> = ({
  user = null,
  token = '',
  quests,
  jobs,
  loading,
  onRefresh,
}) => {
  const { toast } = useToast();
  const [search, setSearch] = useState('');
  const [filterType, setFilterType] = useState<QuestFilter>('available');
  const [viewMode, setViewMode] = useState<ViewMode>('cards');
  const [actionLoading, setActionLoading] = useState<Record<string, boolean>>({});

  const effectiveToken = (token || user?.tokens?.questToken || '').trim();
  const runningJobs = Array.from(jobs.values()).filter((j) => isJobActive(j));

  const isQuestExpired = (q: QuestDTO) => {
    if (q.status.expired) return true;
    if (q.status.expiresAt) {
      const exp = new Date(q.status.expiresAt).getTime();
      return !isNaN(exp) && exp <= Date.now();
    }
    return false;
  };

  const isQuestUsable = (q: QuestDTO) => {
    if (isQuestExpired(q)) return false;
    if (q.status.completed) return true;
    return q.task.type !== 'STREAM_ON_DESKTOP' && q.task.type !== 'UNKNOWN';
  };

  const activeQuests = useMemo(() => quests.filter(isQuestUsable), [quests]);

  const counts = useMemo(
    () => ({
      available: activeQuests.filter((q) => !q.status.completed).length,
      all: activeQuests.length,
      running: activeQuests.filter((q) => isJobActive(jobs.get(q.id))).length,
      completed: activeQuests.filter((q) => q.status.completed).length,
      claimable: activeQuests.filter((q) => q.status.completed && !q.status.claimed).length,
      video: activeQuests.filter((q) => !q.status.completed && q.task.type.includes('VIDEO')).length,
      game: activeQuests.filter((q) => !q.status.completed && !q.task.type.includes('VIDEO')).length,
    }),
    [activeQuests, jobs]
  );

  const withLoading = async (key: string, fn: () => Promise<void>) => {
    setActionLoading((prev) => ({ ...prev, [key]: true }));
    try {
      await fn();
    } finally {
      setActionLoading((prev) => ({ ...prev, [key]: false }));
    }
  };

  const handleStartQuest = (questId: string) => {
    if (!effectiveToken) {
      toast.warning('Vui lòng kết nối tài khoản Discord trước khi bắt đầu');
      return;
    }
    withLoading(questId, async () => {
      try {
        await questApi.startQuest(effectiveToken, questId);
        toast.success('Đã bắt đầu chạy nhiệm vụ');
        onRefresh();
      } catch (err: any) {
        toast.error(`Lỗi khi bắt đầu quest: ${err?.message || err}`);
      }
    });
  };

  const handleStopQuest = (questId: string) => {
    if (!effectiveToken) return;
    withLoading(questId, async () => {
      try {
        await questApi.stopQuest(effectiveToken, questId);
        toast.info('Đã dừng nhiệm vụ');
        onRefresh();
      } catch (err: any) {
        toast.error(`Lỗi khi dừng quest: ${err?.message || err}`);
      }
    });
  };

  const handleEnrollQuest = (questId: string) => {
    if (!effectiveToken) {
      toast.warning('Vui lòng kết nối tài khoản Discord trước khi nhận quest');
      return;
    }
    withLoading(questId, async () => {
      try {
        await questApi.enrollQuest(effectiveToken, questId);
        toast.success('Đã nhận nhiệm vụ');
        onRefresh();
      } catch (err: any) {
        toast.error(`Lỗi khi nhận quest: ${err?.message || err}`);
      }
    });
  };

  const handleStartAll = () => {
    if (!effectiveToken) {
      toast.warning('Vui lòng kết nối tài khoản Discord trước khi chạy');
      return;
    }
    withLoading('all', async () => {
      try {
        await questApi.startAllQuests(effectiveToken);
        toast.success('Đã kích hoạt toàn bộ nhiệm vụ khả dụng');
        onRefresh();
      } catch (err: any) {
        toast.error(`Lỗi khi bắt đầu tất cả: ${err?.message || err}`);
      }
    });
  };

  const handleStopAll = () => {
    if (!effectiveToken) return;
    withLoading('all', async () => {
      try {
        await questApi.stopAllQuests(effectiveToken);
        toast.info('Đã dừng toàn bộ nhiệm vụ đang chạy');
        onRefresh();
      } catch (err: any) {
        toast.error(`Lỗi khi dừng tất cả: ${err?.message || err}`);
      }
    });
  };

  const handleClaim = (questId: string) => {
    if (!effectiveToken) return;
    withLoading(questId, async () => {
      try {
        await questApi.claimQuest(effectiveToken, questId);
        toast.success('Đã nhận thưởng thành công');
        onRefresh();
      } catch (err: any) {
        toast.error(`Lỗi nhận thưởng: ${err?.message || err}`);
      }
    });
  };

  const handleClaimAll = () => {
    if (!effectiveToken) return;
    const claimableQuests = activeQuests.filter((q) => q.status.completed && !q.status.claimed);
    if (claimableQuests.length === 0) return;

    withLoading('claimAll', async () => {
      let claimedCount = 0;
      for (const q of claimableQuests) {
        try {
          await questApi.claimQuest(effectiveToken, q.id);
          claimedCount += 1;
        } catch {
          // Skip individual failures and continue claiming remaining rewards
        }
      }
      if (claimedCount > 0) {
        toast.success(`Đã nhận thưởng ${claimedCount}/${claimableQuests.length} nhiệm vụ`);
        onRefresh();
      } else {
        toast.error('Không thể nhận thưởng tự động, vui lòng thử lại từng mục');
      }
    });
  };

  const filteredQuests = useMemo(() => {
    return activeQuests.filter((q) => {
      const activeJob = jobs.get(q.id);
      const isRunning = isJobActive(activeJob);

      if (filterType === 'available' && q.status.completed) return false;
      if (filterType === 'running' && !isRunning) return false;
      if (filterType === 'completed' && !q.status.completed) return false;
      if (filterType === 'video' && (q.status.completed || !q.task.type.includes('VIDEO'))) return false;
      if (filterType === 'game' && (q.status.completed || q.task.type.includes('VIDEO'))) return false;

      if (search.trim()) {
        const query = search.toLowerCase();
        const matchesName = q.name.toLowerCase().includes(query);
        const matchesApp = q.application.name.toLowerCase().includes(query);
        const matchesReward = (q.rewards.name || '').toLowerCase().includes(query);
        return matchesName || matchesApp || matchesReward;
      }
      return true;
    });
  }, [activeQuests, jobs, filterType, search]);

  const renderCardButton = (
    quest: QuestDTO,
    isRunning: boolean,
    isCompleted: boolean,
    isExpired: boolean
  ) => {
    const isLoading = actionLoading[quest.id];
    const spinner = <Loader2 className="w-3.5 h-3.5 animate-spin" />;

    if (isCompleted) {
      if (quest.status.claimed) {
        return (
          <div className="w-full h-9 rounded-lg text-xs font-semibold text-emerald-400 bg-emerald-500/10 border border-emerald-500/25 flex items-center justify-center gap-1.5">
            <Check className="w-3.5 h-3.5" />
            <span>Đã nhận thưởng</span>
          </div>
        );
      }
      return (
        <button
          type="button"
          onClick={() => handleClaim(quest.id)}
          disabled={isLoading}
          className="btn-primary w-full h-9 justify-center text-xs font-semibold"
        >
          {isLoading ? spinner : <Gift className="w-3.5 h-3.5" />}
          <span>Nhận thưởng</span>
        </button>
      );
    }

    if (isRunning) {
      return (
        <button
          type="button"
          onClick={() => handleStopQuest(quest.id)}
          disabled={isLoading}
          className="btn-danger w-full h-9 justify-center text-xs font-semibold"
        >
          {isLoading ? spinner : <Square className="w-3 h-3 fill-current" />}
          <span>Dừng Quest</span>
        </button>
      );
    }

    if (isExpired) {
      return (
        <div className="w-full h-9 rounded-lg text-xs font-mono text-slate-500 bg-canvas border border-line flex items-center justify-center">
          Đã hết hạn
        </div>
      );
    }

    if (!quest.status.enrolled) {
      return (
        <button
          type="button"
          onClick={() => handleEnrollQuest(quest.id)}
          disabled={isLoading}
          className="btn-secondary w-full h-9 justify-center text-xs font-semibold"
        >
          {isLoading && spinner}
          <span>Nhận Quest</span>
        </button>
      );
    }

    return (
      <button
        type="button"
        onClick={() => handleStartQuest(quest.id)}
        disabled={isLoading}
        className="btn-primary w-full h-9 justify-center text-xs font-semibold"
      >
        {isLoading && spinner}
        <span>Chạy Quest</span>
      </button>
    );
  };

  const renderQuestsGrid = () => {
    if (!effectiveToken) {
      return (
        <EmptyState
          title="Chưa kết nối tài khoản Discord"
          description="Vui lòng kết nối tài khoản Discord ở thanh bên để tự động tải và chạy Quests."
        />
      );
    }

    if (loading && quests.length === 0) {
      return (
        <div className="surface py-20 flex flex-col items-center justify-center gap-3 text-xs text-slate-400">
          <Loader2 className="w-6 h-6 animate-spin text-white" />
          <span>Đang tải danh sách nhiệm vụ từ Discord...</span>
        </div>
      );
    }

    if (filteredQuests.length === 0) {
      return (
        <EmptyState
          title={quests.length === 0 ? 'Tài khoản chưa có nhiệm vụ nào' : 'Không có nhiệm vụ phù hợp'}
          description={
            quests.length === 0
              ? 'Discord chưa mở nhiệm vụ cho tài khoản này lúc này.'
              : 'Thử chọn bộ lọc khác hoặc kiểm tra mục "Đang mở".'
          }
        />
      );
    }

    return (
      <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
        {filteredQuests.map((quest) => {
          const activeJob = jobs.get(quest.id);
          const isRunning = isJobActive(activeJob);
          const progress = activeJob ? activeJob.progressPercent : quest.task.progressPercent;
          const isCompleted = quest.status.completed || activeJob?.status === 'completed';
          const isExpired = isQuestExpired(quest);
          const isVideo = quest.task.type.includes('VIDEO');
          const expiry = formatShortDate(quest.status.expiresAt);
          const showProgress = (isRunning || progress > 0) && !isCompleted;

          return (
            <div
              key={quest.id}
              className={`surface overflow-hidden flex flex-col justify-between transition-colors ${
                isRunning
                  ? 'border-white/50 shadow-[0_0_0_1px_rgba(255,255,255,0.12)]'
                  : 'hover:border-line-strong'
              }`}
            >
              {/* Banner Thumbnail */}
              <div className="relative h-40 w-full bg-canvas overflow-hidden border-b border-line">
                <QuestBanner quest={quest} />
                <div className="absolute inset-0 bg-gradient-to-t from-[#0D0F13] via-transparent to-transparent opacity-80 pointer-events-none" />
                <div className="absolute top-2.5 left-2.5 flex items-center gap-1.5">
                  <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-black/75 border border-white/10 text-[10px] font-mono uppercase text-slate-200 backdrop-blur-sm">
                    {isVideo ? <Video className="w-3 h-3" /> : <Gamepad2 className="w-3 h-3" />}
                    {isVideo ? 'Video' : 'Game'}
                  </span>
                  {isRunning && (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-emerald-500/20 border border-emerald-500/40 text-[10px] font-mono uppercase text-emerald-300 backdrop-blur-sm">
                      <StatusDot tone="ok" />
                      Đang chạy
                    </span>
                  )}
                </div>
                {progress > 0 && !isCompleted && (
                  <span className="absolute top-2.5 right-2.5 px-2 py-0.5 rounded bg-black/75 border border-white/10 text-[11px] font-mono text-white backdrop-blur-sm">
                    {progress.toFixed(0)}%
                  </span>
                )}
              </div>

              {/* Card Body */}
              <div className="p-4 space-y-3 flex-1 flex flex-col justify-between">
                <div className="space-y-2">
                  <div className="flex items-center justify-between gap-2 text-xs text-slate-400">
                    <span className="truncate font-medium text-slate-300">{quest.application.name}</span>
                    {expiry && (
                      <span
                        className={`shrink-0 inline-flex items-center gap-1 font-mono text-[11px] ${
                          expiry.isExpired ? 'text-slate-500' : 'text-slate-400'
                        }`}
                      >
                        <Clock className="w-3 h-3" />
                        {expiry.label}
                      </span>
                    )}
                  </div>

                  <h3 className="text-sm font-bold text-white tracking-tight leading-snug line-clamp-1">
                    {quest.name}
                  </h3>

                  <div className="flex items-center gap-2 text-xs text-slate-400">
                    <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded bg-canvas border border-line text-slate-200 font-medium truncate">
                      <Gift className="w-3 h-3 text-slate-300 shrink-0" />
                      <span className="truncate">{quest.rewards.name || '200 Orbs'}</span>
                    </span>
                  </div>

                  {showProgress && (
                    <div className="pt-1 space-y-1">
                      <ProgressBar value={progress} tone="brand" />
                      {isRunning && (
                        <p className="text-[11px] font-mono text-slate-300 truncate">
                          {activeJob?.message || `Đang chạy (${activeJob?.currentSeconds || 0}s)`}
                        </p>
                      )}
                    </div>
                  )}
                </div>

                <div className="pt-1">
                  {renderCardButton(quest, isRunning, isCompleted, isExpired)}
                </div>
              </div>
            </div>
          );
        })}
      </div>
    );
  };

  const renderQuestsTable = () => (
    <div className="surface overflow-hidden">
      <div className="overflow-x-auto">
        <div className="min-w-[780px]">
          <div className="grid grid-cols-[minmax(260px,3fr)_90px_minmax(130px,1.5fr)_110px_minmax(140px,1.5fr)_120px] gap-4 px-4 h-10 items-center border-b border-line text-[11px] font-mono uppercase tracking-wider text-slate-400">
            <span>Nhiệm vụ</span>
            <span>Loại</span>
            <span>Phần thưởng</span>
            <span>Thời hạn</span>
            <span>Tiến độ</span>
            <span className="text-right">Thao tác</span>
          </div>

          {filteredQuests.length === 0 ? (
            <EmptyState title="Không có nhiệm vụ phù hợp" />
          ) : (
            <div className="divide-y divide-line">
              {filteredQuests.map((quest) => {
                const activeJob = jobs.get(quest.id);
                const isRunning = isJobActive(activeJob);
                const progress = activeJob ? activeJob.progressPercent : quest.task.progressPercent;
                const isCompleted = quest.status.completed || activeJob?.status === 'completed';
                const isExpired = isQuestExpired(quest);
                const isVideo = quest.task.type.includes('VIDEO');
                const expiry = formatShortDate(quest.status.expiresAt);

                return (
                  <div
                    key={quest.id}
                    className="px-4 py-3 grid grid-cols-[minmax(260px,3fr)_90px_minmax(130px,1.5fr)_110px_minmax(140px,1.5fr)_120px] gap-4 items-center hover:bg-overlay/50"
                  >
                    <div className="flex items-center gap-3 min-w-0">
                      <QuestThumbnail quest={quest} size="md" />
                      <div className="min-w-0">
                        <p className="text-xs font-semibold text-white truncate">{quest.name}</p>
                        <p className="text-[11px] text-slate-400 truncate">{quest.application.name}</p>
                      </div>
                    </div>

                    <div className="text-xs text-slate-300 flex items-center gap-1.5">
                      {isVideo ? <Video className="w-3.5 h-3.5" /> : <Gamepad2 className="w-3.5 h-3.5" />}
                      <span>{isVideo ? 'Video' : 'Game'}</span>
                    </div>

                    <div className="text-xs text-slate-200 truncate">{quest.rewards.name || '200 Orbs'}</div>

                    <div className="text-xs font-mono text-slate-400">{expiry?.label || '—'}</div>

                    <div className="flex items-center gap-2">
                      <ProgressBar value={progress} tone={isCompleted ? 'ok' : 'brand'} />
                      <span className="text-xs font-mono text-slate-300 w-9 text-right">
                        {progress.toFixed(0)}%
                      </span>
                    </div>

                    <div>{renderCardButton(quest, isRunning, isCompleted, isExpired)}</div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );

  return (
    <div className="space-y-5 max-w-6xl mx-auto">
      <PageHeader
        title="Auto Quest"
        description="Tự động hoàn thành Quest trên Discord để nhận Orbs và quà."
        meta={
          <>
            <span className="inline-flex items-center gap-1.5 text-xs font-mono text-slate-300">
              <StatusDot tone={effectiveToken ? 'ok' : 'warn'} />
              {effectiveToken ? `${counts.available} đang mở / ${counts.all} tổng` : 'Chưa kết nối'}
            </span>
            {runningJobs.length > 0 && (
              <span className="text-xs font-mono text-emerald-400">
                {runningJobs.length} đang chạy
              </span>
            )}
            <span className="text-xs font-mono text-slate-400">
              {counts.completed} hoàn thành
            </span>
          </>
        }
        actions={
          <>
            <button
              type="button"
              onClick={() => onRefresh()}
              disabled={loading || !effectiveToken}
              className="btn-secondary btn-sm"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
              <span>Làm mới</span>
            </button>

            {counts.claimable > 0 && (
              <button
                type="button"
                onClick={handleClaimAll}
                disabled={actionLoading.claimAll}
                className="btn-secondary btn-sm text-emerald-300 border-emerald-500/30 hover:border-emerald-400/50"
              >
                {actionLoading.claimAll ? (
                  <Loader2 className="w-3.5 h-3.5 animate-spin" />
                ) : (
                  <Gift className="w-3.5 h-3.5" />
                )}
                <span>Nhận thưởng ({counts.claimable})</span>
              </button>
            )}

            {runningJobs.length > 0 && (
              <button
                type="button"
                onClick={handleStopAll}
                disabled={actionLoading.all}
                className="btn-danger btn-sm"
              >
                Dừng tất cả ({runningJobs.length})
              </button>
            )}

            <button
              type="button"
              onClick={handleStartAll}
              disabled={actionLoading.all || counts.available === 0 || !effectiveToken}
              className="btn-primary btn-sm px-4"
            >
              {actionLoading.all ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <Play className="w-3 h-3 fill-current" />
              )}
              <span>Chạy toàn bộ Quests</span>
            </button>
          </>
        }
      />

      {runningJobs.length > 0 && (
        <div className="surface px-4 py-3 border-white/25 flex flex-col sm:flex-row sm:items-center justify-between gap-2">
          <div className="flex items-center gap-2.5 min-w-0">
            <StatusDot tone="ok" />
            <span className="text-xs font-medium text-white truncate">
              Đang chạy {runningJobs.length} nhiệm vụ:{' '}
              <span className="font-mono text-slate-300">
                {runningJobs.map((j) => `${j.questName || j.questId} (${j.progressPercent.toFixed(0)}%)`).join(' · ')}
              </span>
            </span>
          </div>
          <button
            type="button"
            onClick={() => setFilterType('running')}
            className="text-xs font-medium text-slate-300 hover:text-white shrink-0 underline underline-offset-4"
          >
            Xem tiến độ
          </button>
        </div>
      )}

      {/* Filter & View Controls */}
      <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-3">
        <SegmentedControl
          ariaLabel="Lọc nhiệm vụ"
          value={filterType}
          onChange={setFilterType}
          options={[
            { value: 'available', label: 'Đang mở', count: counts.available },
            { value: 'running', label: 'Đang chạy', count: counts.running },
            { value: 'video', label: 'Video', count: counts.video },
            { value: 'game', label: 'Game', count: counts.game },
            { value: 'completed', label: 'Hoàn thành', count: counts.completed },
            { value: 'all', label: 'Khả dụng', count: counts.all },
          ]}
        />

        <div className="flex items-center gap-2">
          <div className="flex items-center p-1 rounded-lg bg-raised border border-line shrink-0">
            <button
              type="button"
              onClick={() => setViewMode('cards')}
              className={`flex items-center gap-1.5 px-2.5 py-1 rounded text-xs font-medium transition-colors ${
                viewMode === 'cards' ? 'bg-white text-black font-semibold' : 'text-slate-400 hover:text-white'
              }`}
            >
              <LayoutGrid className="w-3.5 h-3.5" />
              <span>Thẻ</span>
            </button>
            <button
              type="button"
              onClick={() => setViewMode('table')}
              className={`flex items-center gap-1.5 px-2.5 py-1 rounded text-xs font-medium transition-colors ${
                viewMode === 'table' ? 'bg-white text-black font-semibold' : 'text-slate-400 hover:text-white'
              }`}
            >
              <List className="w-3.5 h-3.5" />
              <span>Bảng</span>
            </button>
          </div>

          <div className="relative w-full sm:w-56">
            <Search className="w-3.5 h-3.5 text-slate-400 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
            <input
              type="search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Tìm nhiệm vụ..."
              className="input pl-8 text-xs w-full"
            />
          </div>
        </div>
      </div>

      {viewMode === 'cards' ? renderQuestsGrid() : renderQuestsTable()}
    </div>
  );
};

export default QuestDashboard;
