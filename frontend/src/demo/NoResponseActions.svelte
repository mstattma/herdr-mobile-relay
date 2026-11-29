<script lang="ts">
  import Button from '$components/ui/Button.svelte';

  let { ondetails }: { ondetails?: () => void } = $props();
</script>

<p class="demo-interaction-hint">Copy controls and Read Aloud are unavailable in the demo.</p>
{#if ondetails}
  <div class="terminal-copy">
    <Button variant="secondary" size="sm" aria-haspopup="dialog" onclick={ondetails}>Session details</Button>
  </div>
{/if}
