import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  AlertCircle,
  ArrowRight,
  CheckCircle2,
  ExternalLink,
  Eye,
  EyeOff,
  Globe,
  KeyRound,
  Loader2,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  X,
  Zap,
} from 'lucide-react';
import { questApi } from '../services/api';
import { AuthUser, SavedAccount, UserSubscription } from '../types';
import { BRAND_NAME } from '../constants/brand';
import { useToast } from './Toast';
import { HCaptchaWidget } from './HCaptchaWidget';
import { useDiscordWebLogin } from '../hooks/useDiscordWebLogin';

interface LoginPageProps {
  onSaveAuth: (user: AuthUser | null, sessionToken: string, subscription: UserSubscription | null) => void;
}

interface CaptchaState {
  sitekey: string;
  rqdata?: string;
  rqtoken?: string;
  service?: string;
}

type FormMode = 'web' | 'token';

export const LoginPage: React.FC<LoginPageProps> = ({ onSaveAuth }) => {
  const { toast } = useToast();
  const [formMode, setFormMode] = useState<FormMode>('web');
  const [error, setError] = useState<string | null>(null);

  const [savedAccounts, setSavedAccounts] = useState<SavedAccount[]>([]);
  const [switchingId, setSwitchingId] = useState<string | null>(null);
  const autoLaunchedRef = useRef(false);

  const [tokenInput, setTokenInput] = useState('');
  const [showToken, setShowToken] = useState(false);
  const [tokenLoading, setTokenLoading] = useState(false);

  const {
    webStatus,
    webError,
    startWebLogin,
    cancelWebLogin,
  } = useDiscordWebLogin({
    onSuccess: (account, sessionToken, subscription) => {
      onSaveAuth(account, sessionToken, subscription);
      toast.success(`Đã lấy Token & đăng nhập: @${account.username}`);
    },
  });

  const [qrSessionId, setQrSessionId] = useState<string | null>(null);
  const [qrImage, setQrImage] = useState<string | null>(null);
  const [qrStatus, setQrStatus] = useState<
    'idle' | 'loading' | 'pending' | 'scanned' | 'captcha' | 'expired' | 'cancelled' | 'error'
  >('idle');
  const [qrError, setQrError] = useState<string | null>(null);
  const [qrCaptcha, setQrCaptcha] = useState<CaptchaState | null>(null);
  const [qrScannedUser, setQrScannedUser] = useState<{ id: string; username: string; avatarUrl?: string } | null>(null);
  const qrSessionRef = useRef<string | null>(null);

  useEffect(() => {
    questApi
      .listSavedAccounts()
      .then((res) => {
        const users = res.users || [];
        setSavedAccounts(users);
        if (users.length === 0 && !autoLaunchedRef.current) {
          autoLaunchedRef.current = true;
          startWebLogin();
        }
      })
      .catch(() => {
        if (!autoLaunchedRef.current) {
          autoLaunchedRef.current = true;
          startWebLogin();
        }
      });
  }, [startWebLogin]);

  const stopQRSession = useCallback(() => {
    if (qrSessionRef.current) {
      questApi.cancelDiscordQR(qrSessionRef.current);
      qrSessionRef.current = null;
    }
    setQrSessionId(null);
    setQrImage(null);
    setQrScannedUser(null);
    setQrCaptcha(null);
    setQrStatus('idle');
  }, []);

  const initQRLogin = useCallback(async () => {
    stopQRSession();
    setQrError(null);
    setQrStatus('loading');
    try {
      const res = await questApi.startDiscordQR();
      qrSessionRef.current = res.sessionId;
      setQrSessionId(res.sessionId);
      setQrImage(res.qrImage);
      setQrStatus('pending');
    } catch (err: any) {
      setQrStatus('error');
      setQrError(err?.message || 'Không thể tải mã QR');
    }
  }, [stopQRSession]);

  useEffect(() => {
    initQRLogin();
    return () => {
      stopQRSession();
    };
  }, [initQRLogin, stopQRSession]);

  const finishTokenLogin = useCallback(
    async (token: string, successMessage: string, cookie?: string) => {
      if (cookie && cookie.trim()) {
        localStorage.setItem('hachiiro_discord_cookie', cookie.trim());
        questApi.saveBadgeCredentials({ token, cookie: cookie.trim() }).catch(() => {});
      }
      const res = await questApi.oauthLogin({ accessToken: token });
      onSaveAuth(res.account, res.sessionToken, res.subscription);
      toast.success(`${successMessage}: @${res.account.username}`);
    },
    [onSaveAuth, toast]
  );

  useEffect(() => {
    if (!qrSessionId) return;
    if (qrStatus !== 'pending' && qrStatus !== 'scanned') return;

    let cancelled = false;
    const timer = setInterval(async () => {
      try {
        const st = await questApi.getDiscordQRStatus(qrSessionId);
        if (cancelled) return;

        if (st.status === 'scanned' && st.scannedUser) {
          setQrStatus('scanned');
          setQrScannedUser(st.scannedUser);
        } else if (st.status === 'captcha' && st.captchaSitekey) {
          clearInterval(timer);
          setQrStatus('captcha');
          setQrCaptcha({
            sitekey: st.captchaSitekey,
            rqdata: st.captchaRqdata,
            rqtoken: st.captchaRqtoken,
            service: st.captchaService,
          });
          setQrError(null);
        } else if (st.status === 'completed' && st.token) {
          clearInterval(timer);
          qrSessionRef.current = null;
          setQrSessionId(null);
          try {
            await finishTokenLogin(st.token, 'Đã đăng nhập qua QR', st.cookie);
          } catch (authErr: any) {
            setQrStatus('error');
            setQrError(authErr?.message || 'Xác thực Token từ QR thất bại');
          }
        } else if (st.status === 'expired' || st.status === 'cancelled' || st.status === 'error') {
          clearInterval(timer);
          setQrStatus(st.status);
          if (st.error) setQrError(st.error);
        }
      } catch {
        // Ignore transient poll errors
      }
    }, 1500);

    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [qrSessionId, qrStatus, finishTokenLogin]);

  const handleQuickSwitch = async (acc: SavedAccount) => {
    setError(null);
    setSwitchingId(acc.id);
    try {
      const res = await questApi.switchSavedAccount(acc.id);
      if (res.account && res.sessionToken) {
        onSaveAuth(res.account, res.sessionToken, res.subscription);
        toast.success(`Đã đăng nhập lại @${res.account.username}`);
      }
    } catch (err: any) {
      setError(err?.message || 'Không thể khôi phục phiên tài khoản đã lưu');
    } finally {
      setSwitchingId(null);
    }
  };

  const handleQRCaptchaVerify = async (captchaKey: string) => {
    if (!qrSessionId) return;
    setQrError(null);
    try {
      const st = await questApi.submitDiscordQRCaptcha(qrSessionId, captchaKey);
      if (st.status === 'completed' && st.token) {
        qrSessionRef.current = null;
        setQrSessionId(null);
        await finishTokenLogin(st.token, 'Đã đăng nhập qua QR', st.cookie);
      } else if (st.status === 'captcha' && st.captchaSitekey) {
        setQrCaptcha({
          sitekey: st.captchaSitekey,
          rqdata: st.captchaRqdata,
          rqtoken: st.captchaRqtoken,
          service: st.captchaService,
        });
        setQrError(st.error || 'Vui lòng giải lại Captcha');
      } else {
        setQrStatus('error');
        setQrError(st.error || 'Xác thực Captcha thất bại');
      }
    } catch (err: any) {
      setQrError(err?.message || 'Xác thực Captcha thất bại');
    }
  };

  const handleDirectTokenLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!tokenInput.trim()) {
      setError('Vui lòng nhập Discord Token');
      return;
    }
    setError(null);
    setTokenLoading(true);
    try {
      await finishTokenLogin(tokenInput.trim(), 'Đã đăng nhập tài khoản Discord');
      setTokenInput('');
    } catch (err: any) {
      setError(err?.message || 'Token Discord không hợp lệ hoặc đã hết hạn');
    } finally {
      setTokenLoading(false);
    }
  };

  return (
    <div className="min-h-screen bg-[#111214] text-[#F2F3F5] flex items-center justify-center p-4 sm:p-6">
      <div className="w-full max-w-[920px] rounded-xl border border-[#2B2D31] bg-[#1E1F22] overflow-hidden shadow-2xl">
        {/* Top Accent Header Strip */}
        <div className="px-6 py-3.5 bg-[#18191C] border-b border-[#2B2D31] flex items-center justify-between gap-4">
          <div className="flex items-center gap-2.5">
            <div className="w-7 h-7 rounded-md bg-[#5865F2] text-white grid place-items-center shrink-0">
              <Zap className="w-4 h-4" />
            </div>
            <span className="text-sm font-bold text-white tracking-tight">{BRAND_NAME}</span>
            <span className="px-2 py-0.5 rounded bg-[#5865F2]/15 text-[#949CF7] text-[11px] font-mono font-semibold">
              DESKTOP
            </span>
          </div>
          <div className="flex items-center gap-2 text-xs text-[#23A55A] font-medium">
            <ShieldCheck className="w-4 h-4 shrink-0" />
            <span className="hidden sm:inline">Mã hóa cục bộ DPAPI</span>
          </div>
        </div>

        {/* Main 2-Column Structured Body */}
        <div className="grid grid-cols-1 md:grid-cols-[minmax(0,1fr)_320px]">
          {/* Left Column: Account Form & Quick Switch */}
          <div className="p-6 sm:p-8 space-y-6">
            {/* Saved Accounts Quick Bar */}
            {savedAccounts.length > 0 && (
              <div className="space-y-2">
                <div className="text-[11px] font-bold uppercase tracking-wider text-[#949BA4]">
                  Tài khoản đã lưu ({savedAccounts.length})
                </div>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                  {savedAccounts.slice(0, 4).map((acc) => (
                    <button
                      key={acc.id}
                      type="button"
                      onClick={() => handleQuickSwitch(acc)}
                      disabled={switchingId === acc.id}
                      className="flex items-center justify-between gap-2 p-2 rounded-lg bg-[#111214] border border-[#2B2D31] hover:border-[#5865F2] transition-colors text-left cursor-pointer"
                    >
                      <div className="flex items-center gap-2 min-w-0">
                        {acc.avatarUrl ? (
                          <img
                            src={acc.avatarUrl}
                            alt={acc.username}
                            className="w-7 h-7 rounded-full object-cover shrink-0"
                          />
                        ) : (
                          <div className="w-7 h-7 rounded-full bg-[#5865F2] text-white text-xs font-bold grid place-items-center shrink-0">
                            {(acc.username?.[0] || 'U').toUpperCase()}
                          </div>
                        )}
                        <div className="min-w-0">
                          <div className="text-xs font-semibold text-white truncate">@{acc.username}</div>
                          <div className="text-[10px] font-mono text-[#23A55A] uppercase">{acc.type || 'user'}</div>
                        </div>
                      </div>
                      {switchingId === acc.id ? (
                        <Loader2 className="w-3.5 h-3.5 animate-spin text-[#5865F2] shrink-0" />
                      ) : (
                        <ArrowRight className="w-3.5 h-3.5 text-[#949BA4] shrink-0" />
                      )}
                    </button>
                  ))}
                </div>
              </div>
            )}

            {/* Heading & Mode Tabs */}
            <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
              <div>
                <h1 className="text-xl font-bold text-white tracking-tight">Đăng nhập Discord</h1>
                <p className="text-xs text-[#949BA4] mt-0.5">
                  {formMode === 'web'
                    ? 'Đăng nhập qua cửa sổ Web chính thức của Discord để tự lấy Token & kiểm tra /users/@me.'
                    : 'Dán trực tiếp Discord User Token hoặc Bot Token.'}
                </p>
              </div>

              <div className="inline-flex rounded-lg bg-[#111214] p-1 border border-[#2B2D31] self-start shrink-0">
                <button
                  type="button"
                  onClick={() => {
                    setFormMode('web');
                    setError(null);
                  }}
                  className={`px-3 py-1.5 rounded-md text-xs font-semibold inline-flex items-center gap-1.5 transition-colors cursor-pointer ${
                    formMode === 'web'
                      ? 'bg-[#5865F2] text-white'
                      : 'text-[#949BA4] hover:text-white'
                  }`}
                >
                  <Globe className="w-3.5 h-3.5" />
                  <span>Discord Web</span>
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setFormMode('token');
                    setError(null);
                    cancelWebLogin();
                  }}
                  className={`px-3 py-1.5 rounded-md text-xs font-semibold inline-flex items-center gap-1.5 transition-colors cursor-pointer ${
                    formMode === 'token'
                      ? 'bg-[#23A55A] text-white'
                      : 'text-[#949BA4] hover:text-white'
                  }`}
                >
                  <KeyRound className="w-3.5 h-3.5" />
                  <span>Token</span>
                </button>
              </div>
            </div>

            {formMode === 'web' ? (
              <div className="space-y-4">
                <div className="p-4 rounded-xl bg-[#111214] border border-[#2B2D31] space-y-2">
                  <div className="text-sm font-semibold text-white flex items-center gap-2">
                    <Globe className="w-4 h-4 text-[#5865F2]" />
                    <span>Đăng nhập trên trang Web Discord (tự động lấy Token)</span>
                  </div>
                  <p className="text-xs text-[#949BA4] leading-relaxed">
                    Cửa sổ Web chính thức của Discord (<span className="font-mono text-[#DBDEE1]">discord.com/login</span>) hỗ trợ đầy đủ Email, Mật khẩu, 2FA, Passkey và Captcha. Ngay khi bạn đăng nhập xong, app tự động kiểm tra Token qua <span className="font-mono text-[#DBDEE1]">/users/@me</span> và vào bảng điều khiển.
                  </p>
                </div>

                {webStatus === 'pending' ? (
                  <div className="p-4 rounded-xl bg-[#5865F2]/10 border border-[#5865F2]/30 space-y-3">
                    <div className="flex items-center gap-2.5 text-sm font-medium text-white">
                      <Loader2 className="w-4 h-4 animate-spin text-[#5865F2] shrink-0" />
                      <span>Đang mở cửa sổ Discord Web — hãy hoàn tất đăng nhập...</span>
                    </div>
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        onClick={startWebLogin}
                        className="px-3 py-1.5 rounded-lg bg-[#2B2D31] hover:bg-[#35373C] text-xs font-medium text-white inline-flex items-center gap-1.5 transition-colors cursor-pointer"
                      >
                        <ExternalLink className="w-3.5 h-3.5" />
                        <span>Mở lại cửa sổ Web</span>
                      </button>
                      <button
                        type="button"
                        onClick={cancelWebLogin}
                        className="px-3 py-1.5 rounded-lg bg-[#F23F43]/15 hover:bg-[#F23F43]/25 text-xs font-medium text-[#F98E90] inline-flex items-center gap-1 transition-colors cursor-pointer ml-auto"
                      >
                        <X className="w-3.5 h-3.5" />
                        <span>Hủy</span>
                      </button>
                    </div>
                  </div>
                ) : (
                  <button
                    type="button"
                    onClick={startWebLogin}
                    disabled={webStatus === 'starting'}
                    className="w-full h-11 rounded-lg bg-[#5865F2] hover:bg-[#4752C4] disabled:opacity-60 text-white text-sm font-semibold inline-flex items-center justify-center gap-2 transition-colors cursor-pointer"
                  >
                    {webStatus === 'starting' ? (
                      <>
                        <Loader2 className="w-4 h-4 animate-spin" />
                        <span>Đang mở Discord Web...</span>
                      </>
                    ) : (
                      <>
                        <ExternalLink className="w-4 h-4" />
                        <span>Mở Discord Web để đăng nhập</span>
                      </>
                    )}
                  </button>
                )}

                {(webError || error) && (
                  <div className="p-2.5 rounded-lg bg-[#F23F43]/15 border border-[#F23F43]/40 text-xs text-[#F98E90] flex items-start gap-2">
                    <AlertCircle className="w-4 h-4 shrink-0 mt-0.5 text-[#F23F43]" />
                    <span>{webError || error}</span>
                  </div>
                )}
              </div>
            ) : (
              <form onSubmit={handleDirectTokenLogin} className="space-y-4">
                <div>
                  <label htmlFor="login-token" className="block text-[11px] font-bold uppercase tracking-wider text-[#B5BAC1] mb-1.5">
                    Discord Token <span className="text-[#F23F43]">*</span>
                  </label>
                  <div className="relative">
                    <input
                      id="login-token"
                      type={showToken ? 'text' : 'password'}
                      value={tokenInput}
                      onChange={(e) => setTokenInput(e.target.value)}
                      placeholder="Dán Discord Token tại đây..."
                      className="w-full h-10 pl-3 pr-10 rounded-lg bg-[#111214] border border-[#2B2D31] focus:border-[#23A55A] focus:outline-none font-mono text-xs text-white placeholder-[#6D6F78]"
                      autoComplete="off"
                    />
                    <button
                      type="button"
                      onClick={() => setShowToken((v) => !v)}
                      aria-label={showToken ? 'Ẩn Token' : 'Hiện Token'}
                      className="absolute right-2.5 top-1/2 -translate-y-1/2 p-1 text-[#949BA4] hover:text-white cursor-pointer"
                    >
                      {showToken ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
                    </button>
                  </div>
                </div>

                {error && (
                  <div className="p-2.5 rounded-lg bg-[#F23F43]/15 border border-[#F23F43]/40 text-xs text-[#F98E90] flex items-start gap-2">
                    <AlertCircle className="w-4 h-4 shrink-0 mt-0.5 text-[#F23F43]" />
                    <span>{error}</span>
                  </div>
                )}

                <button
                  type="submit"
                  disabled={tokenLoading}
                  className="w-full h-10 rounded-lg bg-[#23A55A] hover:bg-[#1A8848] disabled:opacity-60 text-white text-sm font-semibold inline-flex items-center justify-center gap-2 transition-colors cursor-pointer"
                >
                  {tokenLoading ? (
                    <>
                      <Loader2 className="w-4 h-4 animate-spin" />
                      <span>Đang xác thực Token...</span>
                    </>
                  ) : (
                    <>
                      <CheckCircle2 className="w-4 h-4" />
                      <span>Đăng nhập bằng Token</span>
                    </>
                  )}
                </button>
              </form>
            )}
          </div>

          {/* Right Column: Dedicated QR Login Panel */}
          <div className="bg-[#18191C] border-t md:border-t-0 md:border-l border-[#2B2D31] p-6 sm:p-8 flex flex-col items-center justify-center text-center space-y-4">
            <div className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full bg-[#111214] border border-[#2B2D31] text-[11px] font-medium text-[#B5BAC1]">
              <span
                className={`w-2 h-2 rounded-full ${
                  qrStatus === 'pending'
                    ? 'bg-[#23A55A]'
                    : qrStatus === 'scanned'
                    ? 'bg-[#F0B232]'
                    : 'bg-[#80848E]'
                }`}
              />
              <span>
                {qrStatus === 'pending'
                  ? 'QR Sẵn sàng'
                  : qrStatus === 'scanned'
                  ? 'Đã quét — xác nhận'
                  : qrStatus === 'loading'
                  ? 'Đang tạo QR...'
                  : 'QR Chưa sẵn sàng'}
              </span>
            </div>

            {qrStatus === 'loading' ? (
              <div className="w-44 h-44 rounded-xl bg-[#111214] border border-[#2B2D31] grid place-items-center">
                <Loader2 className="w-6 h-6 animate-spin text-[#00A8FC]" />
              </div>
            ) : qrStatus === 'captcha' && qrCaptcha ? (
              <div className="w-full p-3 rounded-xl bg-[#111214] border border-[#2B2D31] space-y-2">
                <p className="text-xs text-[#F2F3F5] font-medium">Giải Captcha để hoàn tất QR</p>
                <HCaptchaWidget
                  sitekey={qrCaptcha.sitekey}
                  rqdata={qrCaptcha.rqdata}
                  onVerify={handleQRCaptchaVerify}
                  onError={(msg) => setQrError(msg)}
                />
              </div>
            ) : qrStatus === 'scanned' && qrScannedUser ? (
              <div className="w-44 h-44 rounded-xl bg-[#111214] border border-[#23A55A] p-4 flex flex-col items-center justify-center space-y-2">
                {qrScannedUser.avatarUrl ? (
                  <img
                    src={qrScannedUser.avatarUrl}
                    alt={qrScannedUser.username}
                    className="w-16 h-16 rounded-full border-2 border-[#23A55A] object-cover"
                  />
                ) : (
                  <div className="w-16 h-16 rounded-full bg-[#23A55A]/20 border border-[#23A55A] grid place-items-center">
                    <Smartphone className="w-7 h-7 text-[#23A55A]" />
                  </div>
                )}
                <p className="text-sm font-semibold text-white">@{qrScannedUser.username}</p>
                <p className="text-[11px] text-[#23A55A]">Xác nhận trên điện thoại</p>
              </div>
            ) : qrImage && qrStatus === 'pending' ? (
              <div className="p-2.5 bg-white rounded-xl border-2 border-[#00A8FC]">
                <img src={qrImage} alt="QR Code Đăng nhập Discord" className="w-40 h-40 block" />
              </div>
            ) : (
              <div className="w-44 h-44 rounded-xl bg-[#111214] border border-[#2B2D31] p-4 flex flex-col items-center justify-center gap-3">
                <p className="text-xs text-[#949BA4] leading-relaxed">
                  {qrError || (qrStatus === 'expired' ? 'Mã QR đã hết hạn.' : 'Không thể tải mã QR.')}
                </p>
              </div>
            )}

            <div className="space-y-1">
              <h2 className="text-sm font-bold text-white">Quét bằng Discord Mobile</h2>
              <p className="text-xs text-[#949BA4] leading-relaxed max-w-[26ch]">
                Mở Discord trên điện thoại → <strong className="text-[#00A8FC]">Quét mã QR</strong> để đăng nhập nhanh, không cần mật khẩu.
              </p>
            </div>

            <button
              type="button"
              onClick={initQRLogin}
              className="px-3 py-1.5 rounded-md bg-[#2B2D31] hover:bg-[#35373C] text-xs font-medium text-[#F2F3F5] inline-flex items-center gap-1.5 transition-colors cursor-pointer"
            >
              <RefreshCw className="w-3.5 h-3.5 text-[#00A8FC]" />
              <span>Làm mới mã QR</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
