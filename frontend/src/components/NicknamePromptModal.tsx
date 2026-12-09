import React, { useEffect, useState } from 'react';
import { motion, AnimatePresence } from 'framer-motion';
import { Loader2, Sparkles, UserCheck, X } from 'lucide-react';
import { generateLabMemberNickname } from '../lib/api';
import { registerBackHandler } from '../lib/backNav';
import { Lang, translations } from '../lib/i18n';

interface Props {
  open: boolean;
  saving?: boolean;
  lang: Lang;
  onComplete: (nickname: string) => void;
}

export const NicknamePromptModal: React.FC<Props> = ({ open, saving = false, lang, onComplete }) => {
  const t = translations[lang].nicknameModal;
  const [value, setValue] = useState('');

  useEffect(() => {
    if (!open) return;
    setValue('');
    return registerBackHandler(() => {
      if (!saving) {
        onComplete(generateLabMemberNickname());
      }
      return true;
    });
  }, [open, saving, onComplete]);

  const handleSave = (e: React.FormEvent) => {
    e.preventDefault();
    const clean = value.trim().slice(0, 32);
    onComplete(clean || generateLabMemberNickname());
  };

  const handleSkip = () => {
    if (saving) return;
    onComplete(generateLabMemberNickname());
  };

  return (
    <AnimatePresence>
      {open && (
        <motion.div
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4 backdrop-blur-md"
          onClick={handleSkip}
        >
          <motion.div
            initial={{ y: 16, opacity: 0, scale: 0.97 }}
            animate={{ y: 0, opacity: 1, scale: 1 }}
            exit={{ y: 16, opacity: 0, scale: 0.97 }}
            onClick={(e) => e.stopPropagation()}
            className="glass-panel w-full max-w-md rounded-3xl border border-cyan-500/30 p-6 shadow-2xl"
          >
            <div className="flex items-start justify-between gap-3">
              <div className="flex items-center gap-3">
                <div className="rounded-2xl bg-gradient-to-br from-emerald-500/20 to-cyan-500/20 p-2.5 text-cyan-300">
                  <Sparkles className="h-5 w-5" />
                </div>
                <div>
                  <span className="rounded-full border border-cyan-500/30 bg-cyan-500/10 px-2 py-0.5 text-[10px] font-bold uppercase tracking-wider text-cyan-200">
                    {t.badge}
                  </span>
                  <h2 className="mt-1 text-base font-bold text-white">{t.title}</h2>
                </div>
              </div>
              <button
                type="button"
                disabled={saving}
                onClick={handleSkip}
                className="rounded-xl p-1.5 text-slate-400 hover:bg-white/10 hover:text-white disabled:opacity-50"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <p className="mt-3 text-xs leading-relaxed text-slate-300">{t.desc}</p>

            <form onSubmit={handleSave} className="mt-4 space-y-3">
              <div>
                <label className="mb-1.5 block text-xs font-medium text-slate-300">{t.label}</label>
                <input
                  type="text"
                  maxLength={32}
                  autoFocus
                  value={value}
                  onChange={(e) => setValue(e.target.value)}
                  placeholder={t.placeholder}
                  className="w-full rounded-xl border border-white/15 bg-slate-950/85 px-3.5 py-2.5 text-sm text-white outline-none focus:border-cyan-400"
                />
                <p className="mt-1.5 text-[11px] text-slate-400">{t.hint}</p>
              </div>

              <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
                <button
                  type="button"
                  disabled={saving}
                  onClick={handleSkip}
                  className="rounded-xl border border-white/15 bg-white/5 px-4 py-2 text-xs font-semibold text-slate-300 hover:bg-white/10 disabled:opacity-50"
                >
                  {t.skipBtn}
                </button>
                <button
                  type="submit"
                  disabled={saving}
                  className="flex items-center gap-1.5 rounded-xl bg-gradient-to-r from-emerald-500 to-cyan-500 px-4 py-2 text-xs font-bold text-slate-950 shadow-lg shadow-emerald-500/20 hover:brightness-110 disabled:opacity-50"
                >
                  {saving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <UserCheck className="h-3.5 w-3.5" />}
                  {t.saveBtn}
                </button>
              </div>
            </form>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  );
};
