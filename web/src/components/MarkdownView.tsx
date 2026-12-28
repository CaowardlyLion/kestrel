import React from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';

interface MarkdownViewProps {
  content: string;
  className?: string;
}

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
          pre: ({ children }) => (
            <pre className="bg-zinc-900/95 dark:bg-black/45 text-zinc-100 border border-black/5 dark:border-white/[0.07] shadow-[inset_0_1px_0_rgba(255,255,255,0.05)] overflow-x-auto">
              {children}
            </pre>
          ),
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
