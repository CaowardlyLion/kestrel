import React, { useState } from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { Check, Copy } from 'lucide-react';

interface MarkdownViewProps {
  content: string;
  className?: string;
}

function extractNodeText(node: React.ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') {
    return String(node);
  }
  if (Array.isArray(node)) {
    return node.map(extractNodeText).join('');
  }
  if (React.isValidElement<{ children?: React.ReactNode }>(node)) {
    return extractNodeText(node.props.children);
  }
  return '';
}

const CodeBlock: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    const text = extractNodeText(children).replace(/\n$/, '');
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      // ignore clipboard errors
    }
  };

  return (
    <div className="relative group/code">
      <button
        type="button"
        onClick={handleCopy}
        title={copied ? 'Copied' : 'Copy code'}
        className={`absolute top-2.5 right-2.5 z-10 inline-flex items-center gap-1 px-2 py-1 rounded-lg text-[11px] font-medium border backdrop-blur-md transition-all duration-150 cursor-pointer ${
          copied
            ? 'opacity-100 bg-emerald-500/20 border-emerald-500/30 text-emerald-300'
            : 'opacity-0 group-hover/code:opacity-100 bg-zinc-800/80 hover:bg-zinc-700/90 border-white/10 text-zinc-300 hover:text-white'
        }`}
      >
        {copied ? (
          <>
            <Check className="w-3 h-3" />
            <span>Copied</span>
          </>
        ) : (
          <>
            <Copy className="w-3 h-3" />
            <span>Copy</span>
          </>
        )}
      </button>
      <pre className="bg-zinc-900/95 dark:bg-black/45 text-zinc-100 border border-black/5 dark:border-white/[0.07] shadow-[inset_0_1px_0_rgba(255,255,255,0.05)] overflow-x-auto">
        {children}
      </pre>
    </div>
  );
};

export const MarkdownView: React.FC<MarkdownViewProps> = ({
  content,
  className = '',
}) => {
  return (
    <div
      className={`kestrel-prose break-words text-zinc-800 dark:text-zinc-200 ${className}`}
    >
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        components={{
          pre: ({ children }) => <CodeBlock>{children}</CodeBlock>,
          code: ({ className: codeClass, children, ...props }) => {
            const isBlock = Boolean(codeClass);
            if (isBlock) {
              return (
                <code className={codeClass} {...props}>
                  {children}
                </code>
              );
            }
            return (
              <code
                className="bg-black/[0.06] dark:bg-white/[0.08] text-zinc-900 dark:text-zinc-100"
                {...props}
              >
                {children}
              </code>
            );
          },
          a: ({ href, children }) => (
            <a
              href={href}
              target="_blank"
              rel="noreferrer"
              className="text-zinc-900 dark:text-zinc-100 underline decoration-zinc-400 dark:decoration-zinc-500 underline-offset-3 hover:decoration-zinc-900 dark:hover:decoration-white transition-colors"
            >
              {children}
            </a>
          ),
        }}
      >
        {content}
      </ReactMarkdown>
    </div>
  );
};
