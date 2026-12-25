import React, { useMemo, useState } from 'react';
import {
  Activity,
  ArrowRight,
  CheckCircle2,
  KeyRound,
  Loader2,
  Play,
  Radio,
  RefreshCw,
  Sparkles,
  Square,
  Target,
  Terminal,
  Tv,
} from 'lucide-react';
import { AuthUser, LogEntry, NavTabId, QuestDTO, QuestJob, StreamStatus } from '../types';
import { questApi, streamApi } from '../services/api';
import { useToast } from './Toast';
import { PageHeader, ProgressBar, Section, StatusBadge, StatusDot, Switch } from './ui';
import { formatPing, levelClass, levelLabel, parseLog } from '../utils/format';

interface DashboardOverviewProps {
  user?: AuthUser | null;
  token: string;
  questConnected: boolean;
  streamConnected: boolean;
  quests: QuestDTO[];
  jobs: Map<string, QuestJob>;
  loadingQuests: boolean;
  onRefreshQuests: () => void;
  streamStatus: StreamStatus | null;
  onRefreshStream: () => void;
  logs: LogEntry[];
  onNavigateTab: (tab: NavTabId) => void;
}

export const DashboardOverview: React.FC<DashboardOverviewProps> = ({
  user,
  token,
  questConnected,
  streamConnected,
  quests,
  jobs,
  loadingQuests,
  onRefreshQuests,
  streamStatus,
  onRefreshStream,
  logs,
  onNavigateTab,
}) => {
  const { toast } = useToast();
  const [streamInput, setStreamInput] = useState('');
  const [streamActionLoading, setStreamActionLoading] = useState(false);
  const [questActionLoading, setQuestActionLoading] = useState<Record<string, boolean>>({});

  const activeUsableQuests = useMemo(
    () =>
      quests.filter((q) => {
        if (q.status.expired) return false;
        if (q.status.expiresAt) {
          const exp = new Date(q.status.expiresAt).getTime();
          if (!isNaN(exp) && exp <= Date.now()) return false;
        }
        return q.status.completed || (q.task.type !== 'STREAM_ON_DESKTOP' && q.task.type !== 'UNKNOWN');
      }),
    [quests]
  );
  const totalQuests = activeUsableQuests.length;
  const runningJobs = useMemo(
    () =>
      Array.from(jobs.values()).filter(
        (j) => j.status === 'running' || j.status === 'enrolling' || j.status === 'idle'
      ),
    [jobs]
  );
  const completedQuests = useMemo(
    () => activeUsableQuests.filter((q) => q.status.completed).length,
    [activeUsableQuests]
  );
  const claimableQuests = useMemo(
    () => activeUsableQuests.filter((q) => q.status.completed && !q.status.claimed).length,
    [activeUsableQuests]
  );
  const streamPlaying = Boolean(streamStatus?.stream?.playing);

  const effectiveToken = token || user?.tokens?.questToken || '';
  const hasQuestToken = Boolean(effectiveToken);
  const hasStreamTokens = Boolean(
    (user?.tokens?.streamMainToken && user?.tokens?.streamViewerToken) ||
      (streamStatus?.config?.hasMainToken && streamStatus?.config?.hasViewerToken)
  );

  const handlePlayStream = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!hasStreamTokens) {
      toast.warning('Vui lòng vào mục Treo Stream để cấu hình đủ 2 Token (Chính + Phụ)');
      onNavigateTab('stream');
      return;
    }
    const query = streamInput.trim();
    if (!query) {
      toast.warning('Vui lòng nhập URL YouTube, Twitch hoặc tên file video');
      return;
    }
    setStreamActionLoading(true);
    try {
      await streamApi.playVideo(query);
      setStreamInput('');
      toast.success('Đã gửi yêu cầu phát video đến Voice Channel');
      onRefreshStream();
    } catch (err: any) {
      toast.error(err?.message || 'Không thể phát video');
    } finally {
      setStreamActionLoading(false);
    }
  };

  const handleToggleFarm = async () => {
    if (!hasStreamTokens) {
      toast.warning('Vui lòng cấu hình 2 Token trong mục Treo Stream trước');
      onNavigateTab('stream');
      return;
    }
    if (!streamStatus) return;
    const targetState = !streamStatus.farm.autoWatch;
    setStreamActionLoading(true);
    try {
      await streamApi.toggleFarm(targetState);
      toast.success(targetState ? 'Đã bật tự động xem kênh' : 'Đã tắt tự động xem kênh');
      onRefreshStream();
    } catch (err: any) {
      toast.error(err?.message || 'Không thể đổi trạng thái cày stream');
    } finally {
      setStreamActionLoading(false);
    }
  };

  const handleStartAll = async () => {
    if (!effectiveToken) {
      toast.warning('Vui lòng kết nối tài khoản Discord trước khi chạy');
      return;
    }
    setQuestActionLoading((prev) => ({ ...prev, all: true }));
    try {
      const res = await questApi.startAllQuests(effectiveToken);
      toast.success(`Đã kích hoạt ${res.startedCount || 0} nhiệm vụ`);
      onRefreshQuests();
    } catch (err: any) {
      toast.error(err?.message || 'Không thể khởi động nhiệm vụ');
    } finally {
      setQuestActionLoading((prev) => ({ ...prev, all: false }));
    }
  };

  const handleStopAll = async () => {
    if (!effectiveToken) return;
    setQuestActionLoading((prev) => ({ ...prev, all: true }));
    try {
      await questApi.stopAllQuests(effectiveToken);
      toast.info('Đã dừng toàn bộ nhiệm vụ đang chạy');
      onRefreshQuests();
    } catch (err: any) {
      toast.error(err?.message || 'Lỗi khi dừng tác vụ');
    } finally {
      setQuestActionLoading((prev) => ({ ...prev, all: false }));
    }
  };

  const handleStopJob = async (questId: string) => {
    if (!effectiveToken) return;
    setQuestActionLoading((prev) => ({ ...prev, [questId]: true }));
    try {
      await questApi.stopQuest(effectiveToken, questId);
      toast.info('Đã dừng tác vụ');
      onRefreshQuests();
    } catch (err: any) {
      toast.error(err?.message || 'Không thể dừng tác vụ');
    } finally {
      setQuestActionLoading((prev) => ({ ...prev, [questId]: false }));
    }
  };

  const recentLogs = useMemo(() => logs.slice(-6).reverse(), [logs]);

  return (
    <div className="space-y-6">
      <PageHeader
        title="Tổng quan hệ thống"
        description="Điều phối nhanh Discord Quests, Treo Stream Voice và theo dõi tiến trình đang chạy."
        actions={
          <button
            type="button"
            onClick={() => {
              onRefreshQuests();
              onRefreshStream();
              toast.info('Đã làm mới dữ liệu');
            }}
            disabled={loadingQuests}
            className="btn-secondary btn-sm"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loadingQuests ? 'animate-spin' : ''}`} />
            <span>Làm mới</span>
          </button>
        }
      />

      {/* 4 Chỉ số trạng thái gọn gàng */}
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-3.5">
        <div className="surface-interactive p-4">
          <div className="flex items-center justify-between text-xs font-medium text-slate-400">
            <span>Nhiệm vụ có sẵn</span>
            <Target className="w-4 h-4 text-[#8ea1ff]" />
          </div>
          <p className="mt-2.5 text-2xl font-bold text-white tabular-nums">{totalQuests}</p>
          <p className="mt-0.5 text-[11px] font-mono text-slate-500">Discord Quests</p>
        </div>

        <div className="surface-interactive p-4">
          <div className="flex items-center justify-between text-xs font-medium text-slate-400">
            <span>Đang cày tự động</span>
            <Activity className="w-4 h-4 text-[#5865F2]" />
          </div>
          <p className="mt-2.5 text-2xl font-bold text-[#9ba5ff] tabular-nums">{runningJobs.length}</p>
          <p className="mt-0.5 text-[11px] font-mono text-slate-500">Tiến trình chạy ngầm</p>
        </div>

        <div className="surface-interactive p-4">
          <div className="flex items-center justify-between text-xs font-medium text-slate-400">
            <span>Đã hoàn thành</span>
            <CheckCircle2 className="w-4 h-4 text-[#23A55A]" />
          </div>
          <div className="mt-2.5 flex items-baseline gap-2">
            <span className="text-2xl font-bold text-white tabular-nums">{completedQuests}</span>
            {claimableQuests > 0 && (
              <span className="text-xs text-[#4ade80] tabular-nums font-medium">
                +{claimableQuests} chờ nhận
              </span>
            )}
          </div>
          <p className="mt-0.5 text-[11px] font-mono text-slate-500">Sẵn sàng nhận thưởng</p>
        </div>

        <div className="surface-interactive p-4">
          <div className="flex items-center justify-between text-xs font-medium text-slate-400">
            <span>Trạng thái Stream</span>
            <Radio className="w-4 h-4 text-[#00A8FC]" />
          </div>
          <p className="mt-2.5 text-sm font-semibold text-white truncate">
            {streamPlaying ? 'Đang phát video' : streamConnected ? 'Đang chờ lệnh' : 'Ngoại tuyến'}
          </p>
          <p className="mt-1.5 text-[11px] text-slate-500 font-mono">
            {formatPing(streamConnected, streamStatus?.bot?.ping)}
          </p>
        </div>
      </div>

      {/* 2 Khối thao tác chính */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
        {/* Khối Quests */}
        <div className="surface p-5 flex flex-col justify-between space-y-4">
          <div className="space-y-3">
            <div className="flex items-center justify-between gap-2">
              <StatusBadge tone="brand">
                <Sparkles className="w-3 h-3" />
                DISCORD QUESTS
              </StatusBadge>
              <StatusBadge tone={hasQuestToken ? 'ok' : 'warn'} dot>
                {hasQuestToken ? 'Đã sẵn sàng' : 'Chưa có Token'}
              </StatusBadge>
            </div>

            <div>
              <h2 className="text-[15px] font-semibold text-white">Tự động cày Quests</h2>
              <p className="text-xs text-slate-400 mt-1 leading-relaxed">
                Tự động nhận và hoàn thành nhiệm vụ Discord để lấy phần thưởng avatar, khung và vật phẩm.
              </p>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <span className="px-2.5 py-1 rounded-md bg-canvas border border-line text-xs text-slate-300 font-mono tabular-nums">
                {totalQuests} nhiệm vụ
              </span>
              {claimableQuests > 0 && (
                <StatusBadge tone="ok">{claimableQuests} quà chờ nhận</StatusBadge>
              )}
            </div>
          </div>

          <div className="pt-3 border-t border-line flex items-center gap-2">
            {!hasQuestToken ? (
              <button
                type="button"
                onClick={() => onNavigateTab('quests')}
                className="btn-primary flex-1"
              >
                <KeyRound className="w-3.5 h-3.5" />
                <span>Cấu hình Token</span>
              </button>
            ) : runningJobs.length > 0 ? (
              <button
                type="button"
                onClick={handleStopAll}
                disabled={questActionLoading.all}
                className="btn-danger flex-1"
              >
                <Square className="w-3 h-3 fill-current" />
                <span>Dừng tất cả ({runningJobs.length})</span>
              </button>
            ) : (
              <button
                type="button"
                onClick={handleStartAll}
                disabled={questActionLoading.all}
                className="btn-primary flex-1"
              >
                <Play className="w-3.5 h-3.5 fill-current" />
                <span>Chạy toàn bộ Quests</span>
              </button>
            )}

            <button
              type="button"
              onClick={() => onNavigateTab('quests')}
              className="btn-secondary text-xs px-3.5"
            >
              <span>Chi tiết</span>
              <ArrowRight className="w-3.5 h-3.5 text-slate-400" />
            </button>
          </div>
        </div>

        {/* Khối Stream Voice */}
        <div className="surface p-5 flex flex-col justify-between space-y-4">
          <div className="space-y-3">
            <div className="flex items-center justify-between gap-2">
              <StatusBadge tone="ok">
                <Tv className="w-3 h-3" />
                STREAM VOICE
              </StatusBadge>
              <StatusBadge tone={hasStreamTokens ? 'ok' : 'warn'} dot>
                {hasStreamTokens ? 'Đã sẵn sàng' : 'Cần 2 Token'}
              </StatusBadge>
            </div>

            <div>
              <h2 className="text-[15px] font-semibold text-white">Phát video &amp; Cày giờ xem</h2>
              <p className="text-xs text-slate-400 mt-1 leading-relaxed">
                Phát video YouTube, Twitch hoặc file cục bộ vào phòng thoại Discord và treo giờ xem.
              </p>
            </div>

            <form onSubmit={handlePlayStream} className="flex flex-col sm:flex-row gap-2">
              <input
                type="text"
                value={streamInput}
                onChange={(e) => setStreamInput(e.target.value)}
                placeholder="Dán link YouTube, Twitch hoặc tên file..."
                className="input flex-1 text-xs"
              />
              <button
                type="submit"
                disabled={streamActionLoading || !streamInput.trim()}
                className="btn-primary shrink-0 px-4"
              >
                {streamActionLoading ? (
                  <Loader2 className="w-4 h-4 animate-spin" />
                ) : (
                  <Play className="w-3.5 h-3.5 fill-current" />
                )}
                <span>Phát</span>
              </button>
            </form>
          </div>

          <div className="pt-3 border-t border-line flex items-center justify-between">
            <div className="flex items-center gap-2.5">
              <Switch
                checked={Boolean(streamStatus?.farm?.autoWatch)}
                onChange={handleToggleFarm}
                disabled={streamActionLoading || !streamConnected}
                label="Bật cày giờ xem (Viewer Farm)"
              />
              <span className="text-xs text-slate-300">Tự động cày giờ xem</span>
            </div>

            <button
              type="button"
              onClick={() => onNavigateTab('stream')}
              className="link text-xs"
            >
              <span>Cấu hình</span>
              <ArrowRight className="w-3.5 h-3.5" />
            </button>
          </div>
        </div>
      </div>

      {runningJobs.length > 0 && (
        <Section
          title="Tiến trình đang chạy"
          description={`${runningJobs.length} nhiệm vụ đang gửi heartbeat đồng thời.`}
        >
          <div className="surface overflow-hidden divide-y divide-line">
            {runningJobs.map((job) => (
              <div
                key={job.questId}
                className="p-4 flex flex-col sm:flex-row sm:items-center justify-between gap-4"
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex items-center gap-2">
                    <StatusDot tone="brand" pulse />
                    <p className="text-sm font-medium text-white truncate">{job.questName}</p>
                  </div>
                  <p className="text-xs text-slate-400 truncate">{job.message}</p>
                  <div className="w-full max-w-md pt-1 flex items-center gap-3">
                    <ProgressBar
                      value={job.progressPercent}
                      tone="brand"
                      label={`Tiến độ ${job.questName}`}
                    />
                    <span className="text-xs font-mono text-[#9ba5ff] tabular-nums shrink-0">
                      {job.progressPercent.toFixed(0)}%
                    </span>
                  </div>
                </div>

                <button
                  type="button"
                  onClick={() => handleStopJob(job.questId)}
                  disabled={questActionLoading[job.questId]}
                  className="btn-danger btn-sm shrink-0"
                >
                  <Square className="w-3 h-3 fill-current" />
                  Dừng
                </button>
              </div>
            ))}
          </div>
        </Section>
      )}

      {/* Nhật ký sự kiện gần nhất */}
      <div className="surface overflow-hidden">
        <div className="flex items-center justify-between px-4 h-10 border-b border-line bg-overlay/40">
          <div className="flex items-center gap-2">
            <Terminal className="w-4 h-4 text-[#23A55A]" />
            <h2 className="text-[13px] font-semibold text-white">Nhật ký gần nhất</h2>
          </div>
          <button type="button" onClick={() => onNavigateTab('logs')} className="link text-xs">
            Xem tất cả ({logs.length})
            <ArrowRight className="w-3.5 h-3.5" />
          </button>
        </div>

        <div className="p-4 font-mono text-xs space-y-2 max-h-56 overflow-y-auto leading-relaxed">
          {recentLogs.length === 0 ? (
            <p className="text-slate-500 italic py-2">Chưa có sự kiện nào được ghi nhận...</p>
          ) : (
            recentLogs.map((log, index) => {
              const p = parseLog(log);
              return (
                <div key={`${log.timestamp}-${index}`} className="flex items-baseline gap-2.5">
                  <span className="text-slate-500 select-none shrink-0 tabular-nums">{p.time}</span>
                  <span className={`font-semibold shrink-0 ${levelClass[p.level]}`}>
                    [{levelLabel[p.level]}]
                  </span>
                  <span className="text-slate-400 shrink-0 truncate max-w-[90px]">{p.source}</span>
                  <span className="text-slate-200 break-words min-w-0">{p.message}</span>
                </div>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
};

export default DashboardOverview;
