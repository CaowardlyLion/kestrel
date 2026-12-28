import React, { useState } from 'react';
import { Feather, Lock, ShieldCheck, Loader2 } from 'lucide-react';
import { useAppStore } from '../stores/appStore';

export const AuthGate: React.FC<{ children: React.ReactNode }> = ({
  children,
}) => {
  const authState = useAppStore((s) => s.authState);
  const authError = useAppStore((s) => s.authError);
  const login = useAppStore((s) => s.login);
  const setupInit = useAppStore((s) => s.setupInit);

  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [localError, setLocalError] = useState<string | null>(null);

  if (authState === 'authenticated') {
    return <>{children}</>;
  }

  if (authState === 'checking') {
    return (
      <div className="min-h-screen flex items-center justify-center bg-canvas text-zinc-900 dark:text-zinc-100">
        <div className="flex flex-col items-center gap-3 animate-fade-in">
          <Loader2 className="w-6 h-6 animate-spin text-zinc-700 dark:text-zinc-300" />
          <p className="text-sm text-zinc-500 dark:text-zinc-400">
            Connecting to Kestrel…
          </p>
        </div>
      </div>
    );
  }

  const isSetup = authState === 'setup';

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setLocalError(null);

    if (!password.trim()) {
      setLocalError('Password is required.');
      return;
    }

    if (isSetup && password !== confirm) {
      setLocalError('Passwords do not match.');
      return;
    }

    setSubmitting(true);
    try {
      if (isSetup) {
        await setupInit(password);
      } else {
        await login(password);
      }
      setPassword('');
      setConfirm('');
    } catch (err) {
      setLocalError(
        err instanceof Error ? err.message : 'Authentication failed',
      );
    } finally {
      setSubmitting(false);
    }
  };

  const errorText = localError || authError;

  return (
    <div className="min-h-screen flex items-center justify-center bg-canvas px-4">
      <div className="w-full max-w-sm rounded-2xl glass-elevated p-7 animate-scale-in">
        <div className="flex items-center gap-3 mb-6">
          <div className="w-10 h-10 rounded-xl bg-zinc-900 text-white dark:bg-white/10 dark:text-white border border-black/10 dark:border-white/15 shadow-[inset_0_1px_0_rgba(255,255,255,0.2)] flex items-center justify-center">
            <Feather className="w-5 h-5" />
          </div>
          <div>
            <h1 className="text-lg font-semibold tracking-tight text-zinc-950 dark:text-white">
              Kestrel
            </h1>
            <p className="text-xs text-zinc-500 dark:text-zinc-400">
              Personal Agent OS
            </p>
          </div>
        </div>

        <h2 className="text-sm font-medium text-zinc-800 dark:text-zinc-200 mb-1 flex items-center gap-2">
          {isSetup ? (
            <>
              <ShieldCheck className="w-4 h-4 text-emerald-500" />
              First-Run Setup
            </>
          ) : (
            <>
              <Lock className="w-4 h-4 text-zinc-600 dark:text-zinc-300" />
              Sign In
            </>
          )}
        </h2>
        <p className="text-xs text-zinc-500 dark:text-zinc-400 mb-5">
          {isSetup
            ? 'Set an owner password to secure your local Kestrel workbench.'
            : 'Enter your owner password to unlock Kestrel.'}
        </p>

        <form onSubmit={handleSubmit} className="space-y-3.5">
          <div>
            <label className="block text-xs font-medium text-zinc-600 dark:text-zinc-400 mb-1.5">
              Password
            </label>
            <input
              type="password"
              autoFocus
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={isSetup ? 'Create a strong password' : '••••••••'}
              className="w-full rounded-xl border border-black/10 dark:border-white/10 bg-white/60 dark:bg-white/[0.04] px-3 py-2 text-sm text-zinc-900 dark:text-zinc-100 placeholder:text-zinc-400 dark:placeholder:text-zinc-500 focus:outline-none focus:border-zinc-900/40 dark:focus:border-white/30 focus:ring-2 focus:ring-zinc-900/10 dark:focus:ring-white/15 transition-all"
            />
          </div>

          {isSetup && (
            <div>
              <label className="block text-xs font-medium text-zinc-600 dark:text-zinc-400 mb-1.5">
                Confirm Password
              </label>
              <input
                type="password"
                value={confirm}
                onChange={(e) => setConfirm(e.target.value)}
                placeholder="Confirm password"
                className="w-full rounded-xl border border-black/10 dark:border-white/10 bg-white/60 dark:bg-white/[0.04] px-3 py-2 text-sm text-zinc-900 dark:text-zinc-100 placeholder:text-zinc-400 dark:placeholder:text-zinc-500 focus:outline-none focus:border-zinc-900/40 dark:focus:border-white/30 focus:ring-2 focus:ring-zinc-900/10 dark:focus:ring-white/15 transition-all"
              />
            </div>
          )}

          {errorText && (
            <div className="rounded-xl bg-red-500/10 border border-red-500/20 px-3 py-2 text-xs text-red-600 dark:text-red-400">
              {errorText}
            </div>
          )}

          <button
            type="submit"
            disabled={submitting}
            className="w-full rounded-xl bg-zinc-900 hover:bg-zinc-800 text-white dark:bg-white dark:hover:bg-zinc-100 dark:text-zinc-950 disabled:opacity-50 text-sm font-medium py-2.5 px-4 transition-all flex items-center justify-center gap-2 cursor-pointer shadow-sm"
          >
            {submitting && <Loader2 className="w-4 h-4 animate-spin" />}
            {isSetup ? 'Initialize Kestrel' : 'Unlock Workbench'}
          </button>
        </form>
      </div>
    </div>
  );
};
