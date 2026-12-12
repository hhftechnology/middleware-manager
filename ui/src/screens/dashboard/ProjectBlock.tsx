import { Info } from 'lucide-react'

import { BrandMark } from '@/components/BrandMark'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Link } from '@/design-system/components/Link'
import { Text } from '@/design-system/components/Text'
import { PRODUCT_NAME, PROJECT_LINKS } from '@/lib/project'

/** Where to read the docs, see the code and ask for help. */
export function ProjectBlock() {
  return (
    <ContentBlock headingLevel={2} data-block="Project">
      <ContentBlock.Header icon={Info}>Project</ContentBlock.Header>
      <ContentBlock.Content>
        <div className="flex flex-col gap-4 sm:flex-row sm:items-center">
          <div className="flex items-center gap-3">
            <BrandMark className="w-12" />
            <Text weight="semibold" color="inherit" className="text-brand-navy">
              {PRODUCT_NAME}
            </Text>
          </div>
          <ul aria-label="Project links" className="flex flex-wrap gap-x-6 gap-y-2 sm:ms-auto">
            {PROJECT_LINKS.map((link) => (
              <li key={link.href}>
                <Link href={link.href} external size="sm">
                  {link.label}
                </Link>
              </li>
            ))}
          </ul>
        </div>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
