import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  AlertCircle,
  CheckCircle2,
  ExternalLink,
  Globe,
  KeyRound,
  Loader2,
  LogOut,
  Plus,
  QrCode,
  RefreshCw,
  Smartphone,
  UserCheck,
  X,
} from 'lucide-react';
import { questApi } from '../services/api';
import { AuthUser, SavedAccount, UserSubscription } from '../types';
import { Dialog } from './ui';
import { useToast } from './Toast';
import { HCaptchaWidget } from './HCaptchaWidget';
import { useDiscordWebLogin } from '../hooks/useDiscordWebLogin';

interface LoginModalProps {
  isOpen: boolean;
  onClose: () => void;
  user: AuthUser | null;
  onSaveAuth: (user: AuthUser | null, sessionToken: string, subscription: UserSubscription | null) => void;
}

interface CaptchaState {
  sitekey: string;
  rqdata?: string;
  rqtoken?: string;
}

export const LoginModal: React.FC<LoginModalProps> = ({
  isOpen,
  onClose,
  user,
  onSaveAuth,
}) => {
  const { toast } = useToast();
  const [addingAccount, setAddingAccount] = useState(false);
  const [savedAccounts, setSavedAccounts] = useState<SavedAccount[]>([]);

  const [error, setError] = useState<string | null>(null);
  const [loginMethod, setLoginMethod] = useState<'web' | 'qr' | 'token'>('web');
  const [tokenInput, setTokenInput] = useState('');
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
      setAddingAccount(false);
      onClose();
    },
  });

  // QR state
  const [qrSessionId, setQrSessionId] = useState<string | null>(null);
  const [qrImage, setQrImage] = useState<string | null>(null);
  const [qrStatus, setQrStatus] = useState<
    'idle' | 'loading' | 'pending' | 'scanned' | 'captcha' | 'expired' | 'cancelled' | 'error'
  >('idle');
  const [qrCaptcha, setQrCaptcha] = useState<CaptchaState | null>(null);
  const [qrScannedUser, setQrScannedUser] = useState<{ id: string; username: string; avatarUrl?: string } | null>(null);
  const qrSessionRef = useRef<string | null>(null);

  useEffect(() => {
    if (!isOpen) {
      setAddingAccount(false);
      setError(null);
      cancelWebLogin();
      return;
    }
    questApi
      .listSavedAccounts()
      .then((res) => setSavedAccounts(res.users || []))
      .catch(() => {});
  }, [isOpen, cancelWebLogin]);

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
    setError(null);
    setQrStatus('loading');
    try {
      const res = await questApi.startDiscordQR();
      qrSessionRef.current = res.sessionId;
      setQrSessionId(res.sessionId);
      setQrImage(res.qrImage);
      setQrStatus('pending');
    } catch (err: any) {
      setQrStatus('error');
      setError(err?.message || 'Không thể khởi tạo mã QR Discord');
    }
  }, [stopQRSession]);

  const showLoginForm = !user || addingAccount;

  useEffect(() => {
    if (isOpen && showLoginForm && loginMethod === 'qr') {
      initQRLogin();
      return () => stopQRSession();
    }
    stopQRSession();
    return undefined;
  }, [isOpen, showLoginForm, loginMethod, initQRLogin, stopQRSession]);

  const finishTokenLogin = useCallback(
    async (tok: string, label: string, cookie?: string) => {
      if (cookie && cookie.trim()) {
        localStorage.setItem('hachiiro_discord_cookie', cookie.trim());
        questApi.saveBadgeCredentials({ token: tok, cookie: cookie.trim() }).catch(() => {});
      }
      const res = await questApi.oauthLogin({ accessToken: tok });
      onSaveAuth(res.account, res.sessionToken, res.subscription);
      toast.success(`${label}: @${res.account.username}`);
      setAddingAccount(false);
      onClose();
    },
    [onSaveAuth, onClose, toast]
  );

  useEffect(() => {
    if (!isOpen || !showLoginForm || loginMethod !== 'qr' || !qrSessionId) return;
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
          });
        } else if (st.status === 'completed' && st.token) {
          clearInterval(timer);
          qrSessionRef.current = null;
          setQrSessionId(null);
          await finishTokenLogin(st.token, 'Đã thêm & chuyển tài khoản', st.cookie);
        } else if (st.status === 'expired' || st.status === 'cancelled' || st.status === 'error') {
          clearInterval(timer);
          setQrStatus(st.status);
          if (st.error) setError(st.error);
        }
      } catch {
        // Ignore transient poll errors
      }
    }, 1500);

    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [isOpen, showLoginForm, loginMethod, qrSessionId, qrStatus, finishTokenLogin]);

  const handleDirectTokenLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!tokenInput.trim()) {
      setError('Vui lòng nhập Discord User Token');
      return;
    }
    setError(null);
    setTokenLoading(true);
    try {
      await finishTokenLogin(tokenInput.trim(), 'Đã kết nối tài khoản');
      setTokenInput('');
    } catch (err: any) {
      setError(err?.message || 'Token Discord không hợp lệ hoặc đã hết hạn');
    } finally {
      setTokenLoading(false);
    }
  };

  const handleQuickSwitch = async (id: string) => {
    try {
      const res = await questApi.switchSavedAccount(id);
      onSaveAuth(res.account, res.sessionToken, res.subscription);
      toast.success(`Đã chuyển sang @${res.account.username}`);
      onClose();
    } catch (err: any) {
      toast.error(err?.message || 'Không thể chuyển tài khoản');
    }
  };

  const handleLogout = () => {
    onSaveAuth(null, '', null);
    onClose();
  };

  return (
    <Dialog
      isOpen={isOpen}
      onClose={onClose}
      title={addingAccount ? 'Thêm tài khoản Discord khác' : user ? 'Tài khoản Discord' : 'Đăng nhập Discord'}
      description={
        addingAccount
          ? 'Đăng nhập tài khoản mới để lưu vào danh sách và chuyển đổi nhanh.'
          : 'Quản lý tài khoản đang dùng hoặc đăng nhập thêm tài khoản khác.'
      }
    >
      {user && !addingAccount ? (
        <div className="space-y-4">
          <div className="flex items-center justify-between gap-3 p-3.5 rounded-lg bg-canvas border border-line">
            <div className="flex items-center gap-3 min-w-0">
              {user.avatarUrl ? (
                <img
                  src={user.avatarUrl}
                  alt={user.username}
                  className="w-10 h-10 rounded-full border border-line shrink-0 object-cover"
                />
              ) : (
                <div className="w-10 h-10 rounded-full bg-white/10 border border-line grid place-items-center shrink-0">
                  <UserCheck className="w-5 h-5 text-white" />
                </div>
              )}
              <div className="min-w-0">
                <p className="text-sm font-semibold text-white truncate">@{user.username}</p>
                <p className="text-xs text-slate-400 truncate font-mono">
                  {user.email || `ID: ${user.id}`}
                </p>
              </div>
            </div>
            <button type="button" onClick={handleLogout} className="btn-danger btn-sm shrink-0">
              <LogOut className="w-3.5 h-3.5" />
              <span>Đăng xuất</span>
            </button>
          </div>

          {savedAccounts.length > 1 && (
            <div className="space-y-1.5">
              <p className="text-[11px] font-mono uppercase text-slate-400">Chuyển nhanh tài khoản khác</p>
              <div className="max-h-36 overflow-y-auto space-y-1.5 pr-1">
                {savedAccounts
                  .filter((a) => a.id !== user.id)
                  .map((a) => (
                    <button
                      key={a.id}
                      type="button"
                      onClick={() => handleQuickSwitch(a.id)}
                      className="w-full p-2.5 rounded-lg bg-canvas hover:bg-overlay border border-line flex items-center justify-between gap-2 text-left transition-colors cursor-pointer"
                    >
                      <div className="flex items-center gap-2.5 min-w-0">
                        {a.avatarUrl ? (
                          <img src={a.avatarUrl} alt={a.username} className="w-6 h-6 rounded-full object-cover" />
                        ) : (
                          <div className="w-6 h-6 rounded-full bg-white/10 grid place-items-center text-[10px] font-bold">
                            {(a.username[0] || 'U').toUpperCase()}
                          </div>
                        )}
                        <span className="text-xs font-medium text-white truncate">@{a.username}</span>
                      </div>
                      <span className="text-[11px] text-slate-300 font-medium">Chuyển</span>
                    </button>
                  ))}
              </div>
            </div>
          )}

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => setAddingAccount(true)}
              className="btn-primary flex-1 justify-center text-xs"
            >
              <Plus className="w-3.5 h-3.5" />
              <span>Đăng nhập thêm Account</span>
            </button>
            <button type="button" onClick={onClose} className="btn-secondary text-xs px-4">
              Đóng
            </button>
          </div>
        </div>
      ) : (
        <div className="space-y-4">
          {user && (
            <button
              type="button"
              onClick={() => {
                setAddingAccount(false);
                setError(null);
              }}
              className="text-xs text-slate-300 hover:text-white cursor-pointer"
            >
              ← Quay lại tài khoản @{user.username}
            </button>
          )}

          <div className="grid grid-cols-3 p-1 rounded-lg bg-canvas border border-line text-xs font-semibold">
            <button
              type="button"
              onClick={() => {
                setLoginMethod('web');
                setError(null);
              }}
              className={`py-2 px-2 rounded-md flex items-center justify-center gap-1.5 transition-colors cursor-pointer ${
                loginMethod === 'web' ? 'bg-[#5865F2] text-white' : 'text-slate-400 hover:text-white'
              }`}
            >
              <Globe className="w-3.5 h-3.5" />
              <span>Discord Web</span>
            </button>
            <button
              type="button"
              onClick={() => {
                setLoginMethod('qr');
                setError(null);
                cancelWebLogin();
              }}
              className={`py-2 px-2 rounded-md flex items-center justify-center gap-1.5 transition-colors cursor-pointer ${
                loginMethod === 'qr' ? 'bg-[#5865F2] text-white' : 'text-slate-400 hover:text-white'
              }`}
            >
              <QrCode className="w-3.5 h-3.5" />
              <span>Quét QR</span>
            </button>
            <button
              type="button"
              onClick={() => {
                setLoginMethod('token');
                setError(null);
                cancelWebLogin();
              }}
              className={`py-2 px-2 rounded-md flex items-center justify-center gap-1.5 transition-colors cursor-pointer ${
                loginMethod === 'token' ? 'bg-[#5865F2] text-white' : 'text-slate-400 hover:text-white'
              }`}
            >
              <KeyRound className="w-3.5 h-3.5" />
              <span>Token</span>
            </button>
          </div>

          {loginMethod === 'web' ? (
            <div className="space-y-3">
              <div className="p-3.5 rounded-lg bg-canvas border border-line space-y-1.5">
                <p className="text-xs font-semibold text-white">Đăng nhập trên trang Web Discord</p>
                <p className="text-[11px] text-slate-400 leading-relaxed">
                  Mở cửa sổ <span className="font-mono text-slate-200">discord.com/login</span> để đăng nhập (hỗ trợ 2FA, Captcha) — app tự lấy Token &amp; xác thực qua <span className="font-mono">/users/@me</span>.
                </p>
              </div>
              {webStatus === 'pending' ? (
                <div className="p-3 rounded-lg bg-[#5865F2]/10 border border-[#5865F2]/30 space-y-2.5">
                  <div className="flex items-center gap-2 text-xs text-white font-medium">
                    <Loader2 className="w-3.5 h-3.5 animate-spin text-[#5865F2]" />
                    <span>Đang chờ đăng nhập trên cửa sổ Discord Web...</span>
                  </div>
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      onClick={startWebLogin}
                      className="btn-secondary btn-sm text-xs"
                    >
                      <ExternalLink className="w-3 h-3" />
                      <span>Mở lại web</span>
                    </button>
                    <button
                      type="button"
                      onClick={cancelWebLogin}
                      className="btn-danger btn-sm text-xs ml-auto"
                    >
                      <X className="w-3 h-3" />
                      <span>Hủy</span>
                    </button>
                  </div>
                </div>
              ) : (
                <button
                  type="button"
                  onClick={startWebLogin}
                  disabled={webStatus === 'starting'}
                  className="btn-primary w-full justify-center text-xs"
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
              {webError && (
                <p className="text-xs text-rose-300 flex items-start gap-1.5">
                  <AlertCircle className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                  <span>{webError}</span>
                </p>
              )}
            </div>
          ) : loginMethod === 'qr' ? (
            <div className="p-4 rounded-lg bg-canvas border border-line flex flex-col items-center text-center space-y-3">
              {qrStatus === 'loading' ? (
                <Loader2 className="w-6 h-6 animate-spin text-white my-12" />
              ) : qrStatus === 'captcha' && qrCaptcha ? (
                <HCaptchaWidget
                  sitekey={qrCaptcha.sitekey}
                  rqdata={qrCaptcha.rqdata}
                  onVerify={async (key) => {
                    if (!qrSessionId) return;
                    const st = await questApi.submitDiscordQRCaptcha(qrSessionId, key);
                    if (st.status === 'completed' && st.token) {
                      await finishTokenLogin(st.token, 'Đã thêm tài khoản QR', st.cookie);
                    }
                  }}
                  onError={(msg) => setError(msg)}
                />
              ) : qrStatus === 'scanned' && qrScannedUser ? (
                <div className="py-4 space-y-2 flex flex-col items-center">
                  <Smartphone className="w-7 h-7 text-emerald-400" />
                  <p className="text-sm font-semibold text-white">@{qrScannedUser.username}</p>
                  <p className="text-xs text-emerald-400">Xác nhận trên điện thoại...</p>
                </div>
              ) : qrImage && qrStatus === 'pending' ? (
                <div className="p-2 bg-white rounded-xl">
                  <img src={qrImage} alt="QR Discord" className="w-40 h-40 block" />
                </div>
              ) : (
                <button type="button" onClick={initQRLogin} className="btn-secondary btn-sm my-8">
                  <RefreshCw className="w-3.5 h-3.5" />
                  <span>Tải lại QR</span>
                </button>
              )}
            </div>
          ) : (
            <form onSubmit={handleDirectTokenLogin} className="space-y-3">
              <input
                type="password"
                value={tokenInput}
                onChange={(e) => setTokenInput(e.target.value)}
                placeholder="Dán mã Discord Token..."
                className="input font-mono text-xs w-full"
                autoComplete="off"
              />
              <button
                type="submit"
                disabled={tokenLoading || !tokenInput.trim()}
                className="btn-primary w-full justify-center text-xs"
              >
                {tokenLoading ? <Loader2 className="w-4 h-4 animate-spin" /> : <CheckCircle2 className="w-4 h-4" />}
                <span>Thêm &amp; Đăng nhập</span>
              </button>
            </form>
          )}

          {error && (
            <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/25 text-xs text-rose-300 flex items-start gap-2">
              <AlertCircle className="w-4 h-4 shrink-0 mt-0.5" />
              <span>{error}</span>
            </div>
          )}
        </div>
      )}
    </Dialog>
  );
};
